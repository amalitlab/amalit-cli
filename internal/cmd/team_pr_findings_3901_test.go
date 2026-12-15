package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// hadron-cli#3901: a READY head can still carry seat findings nobody gave a disposition, and the
// delivery is then sent back. pr readiness and pr ready say so: a notice, never a gate.

const (
	readyReply3901    = `{"data":{"pullRequestReadiness":{"ready":true,"head":"` + prHead1664 + `","slots":[{"slot":"local","currentTaskId":"s1","state":"FINISHED","verdict":"APPROVE","head":"` + prHead1664 + `","counts":true}]}}}`
	notReadyReply3901 = `{"data":{"pullRequestReadiness":{"ready":false,"head":"` + prHead1664 + `","slots":[{"slot":"local","currentTaskId":null,"state":"MISSING","verdict":null,"head":null,"counts":false}]}}}`
	receiptReply3901  = `{"data":{"recordReadyCall":{"task":{"id":"build-id","handle":"AT0.7","status":"STARTED"},"action":{"code":"pr.ready","state":"WITHHELD","taskLoc":null,"taskUrn":null}}}}`
	buildReply3901    = `{"data":{"agentTask":{"id":"build-id","appId":"app-id"}}}`
	refusedReply3901  = `{"errors":[{"message":"no such\nfield","extensions":{"code":"FORBIDDEN"}}],"data":null}`
	noneReply3901     = `{"data":{"agentTasksPage":{"total":0,"hasMore":false,"items":[]}}}`
)

func seatPage3901(hasMore bool, items ...string) string {
	more := "false"
	if hasMore {
		more = "true"
	}
	return `{"data":{"agentTasksPage":{"total":2,"hasMore":` + more + `,"items":[` + strings.Join(items, ",") + `]}}}`
}

const (
	seatOne3901 = `{"id":"s1","handle":"AT0.7.1","result":{"findings":{"total":5}},"findingDispositions":{"total":2}}`
	seatTwo3901 = `{"id":"s2","handle":"AT0.7.2","result":{"findings":{"total":6}},"findingDispositions":{"total":0}}`
)

// prReadyReplies3901 is what a `pr` fake serves: the operation under test and, for the two verbs
// that may make them, the two further reads, answering that no seat finding is undisposed.
func prReadyReplies3901(op, reply string) map[string]string {
	replies := map[string]string{op: reply}
	if op == "PRReady" || op == "PRReadiness" {
		replies["PRBuildTask"], replies["PRUndisposedSeats"] = buildReply3901, noneReply3901
	}
	return replies
}

func prBindingReplies3901(op, reply string) map[string]string {
	replies := prReadyReplies3901(op, reply)
	replies["TeamAppIdentity"] = teamAppIdentityJSON
	return replies
}

type run3901 struct {
	out     string
	calls   map[string][]map[string]any
	queries map[string]string
	err     error
}

// runPR3901 serves each operation's replies in order; the last one repeats.
func runPR3901(t *testing.T, replies map[string][]string, args ...string) run3901 {
	t.Helper()
	var mu sync.Mutex
	calls := map[string][]map[string]any{}
	queries := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"capabilities":[]}`)
			return
		}
		var body struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
			Query         string         `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		n := len(calls[body.OperationName])
		calls[body.OperationName] = append(calls[body.OperationName], body.Variables)
		queries[body.OperationName] = body.Query
		mu.Unlock()
		queue := replies[body.OperationName]
		if len(queue) == 0 {
			t.Errorf("unexpected operation %q", body.OperationName)
			queue = []string{refusedReply3901}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, queue[min(n, len(queue)-1)])
	}))
	t.Cleanup(srv.Close)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"coding", "pr", "--server", srv.URL}, args...))
	err := root.Execute()
	mu.Lock()
	defer mu.Unlock()
	return run3901{out: out.String(), calls: calls, queries: queries, err: err}
}

func readinessArgs3901(extra ...string) []string {
	return append([]string{"readiness", "hrn:agenttask:hadronmemory.com:team:AT0.7", "--head", prHead1664}, extra...)
}

func readyArgs3901(extra ...string) []string {
	return append([]string{"ready", "hrn:agenttask:hadronmemory.com:team:AT0.7", "--head", prHead1664}, extra...)
}

func noticeLines3901(out string) []string {
	lines := []string{}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "notice:") {
			lines = append(lines, l)
		}
	}
	return lines
}

func undisposed3901(t *testing.T, out string) any {
	t.Helper()
	var dto map[string]any
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	value, present := dto["undisposedFindings"]
	if !present {
		t.Fatalf("undisposedFindings key absent: %s", out)
	}
	return value
}

func TestPRReadinessNamesUndisposedSeatFindings3901(t *testing.T) {
	for _, verb := range []string{"readiness", "ready"} {
		t.Run(verb, func(t *testing.T) {
			args := readinessArgs3901
			first := map[string][]string{"PRReadiness": {readyReply3901}}
			wantRef := "hrn:agenttask:hadronmemory.com:team:AT0.7"
			if verb == "ready" {
				args = readyArgs3901
				first = map[string][]string{"PRReady": {receiptReply3901}}
				wantRef = "build-id" // the id the receipt named
			}
			first["PRBuildTask"] = []string{buildReply3901}
			// two pages: the count must cover both
			first["PRUndisposedSeats"] = []string{seatPage3901(true, seatOne3901), seatPage3901(false, seatTwo3901)}

			got := runPR3901(t, first, args()...)
			if got.err != nil {
				t.Fatal(got.err)
			}
			lines := noticeLines3901(got.out)
			if len(lines) != 1 || !strings.Contains(lines[0], "9 seat findings have no disposition") ||
				!strings.Contains(lines[0], "AT0.7.1") || !strings.Contains(lines[0], "AT0.7.2") {
				t.Fatalf("notice: %q\n%s", lines, got.out)
			}
			if ref := got.calls["PRBuildTask"][0]["taskRef"]; ref != wantRef {
				t.Fatalf("build task ref %v, want %v", ref, wantRef)
			}
			pages := got.calls["PRUndisposedSeats"]
			if len(pages) != 2 || pages[0]["offset"] != float64(0) || pages[1]["offset"] != float64(1) {
				t.Fatalf("pages: %v", pages)
			}
			for _, p := range pages {
				if p["appRef"] != "app-id" || p["parentTaskRef"] != "build-id" {
					t.Fatalf("scope: %v", p)
				}
			}

			if q := got.queries["PRUndisposedSeats"]; !strings.Contains(q, "unresolvedFindings: true") {
				t.Fatalf("the list is not narrowed to unresolved findings: %s", q)
			}

			got = runPR3901(t, first, args("--json")...)
			if got.err != nil {
				t.Fatal(got.err)
			}
			want := map[string]any{"count": float64(9), "unavailable": nil, "tasks": []any{
				map[string]any{"id": "s1", "handle": "AT0.7.1", "count": float64(3)},
				map[string]any{"id": "s2", "handle": "AT0.7.2", "count": float64(6)},
			}}
			if v := undisposed3901(t, got.out); !reflect.DeepEqual(v, want) {
				t.Fatalf("json: %s", got.out)
			}
		})
	}
}

func TestPRReadinessWithNothingUndisposedKeepsItsText3901(t *testing.T) {
	replies := map[string][]string{"PRReadiness": {readyReply3901}, "PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {noneReply3901}}
	got := runPR3901(t, replies, readinessArgs3901()...)
	if got.err != nil {
		t.Fatal(got.err)
	}
	if len(noticeLines3901(got.out)) != 0 || !strings.HasPrefix(got.out, "READY  head ") || strings.Count(got.out, "\n") != 3 {
		t.Fatalf("text changed: %q", got.out)
	}
	if len(got.calls["PRUndisposedSeats"]) != 1 {
		t.Fatalf("the list was not read: %v", got.calls)
	}
	got = runPR3901(t, replies, readinessArgs3901("--json")...)
	want := map[string]any{"count": float64(0), "unavailable": nil, "tasks": []any{}}
	if v := undisposed3901(t, got.out); !reflect.DeepEqual(v, want) {
		t.Fatalf("json: %s", got.out)
	}
}

func TestPRNotReadyReadsNoFindings3901(t *testing.T) {
	got := runPR3901(t, map[string][]string{"PRReadiness": {notReadyReply3901}}, readinessArgs3901("--json")...)
	if got.err != nil {
		t.Fatal(got.err)
	}
	if len(got.calls) != 1 {
		t.Fatalf("extra reads on NOT READY: %v", got.calls)
	}
	if v := undisposed3901(t, got.out); v != nil {
		t.Fatalf("json: %s", got.out)
	}
}

// A failed extra read keeps the verdict and the exit code, and never prints a count.
func TestPRReadinessCountReadFailureKeepsTheVerdict3901(t *testing.T) {
	noResult := `{"id":"s1","handle":"AT0.7.1","result":null,"findingDispositions":{"total":0}}`
	// A scalar the server left out or nulled decodes as zero or false unless the client looks.
	task := func(findings, dispositions string) string {
		return `{"id":"s1","handle":"AT0.7.1","result":{"findings":` + findings + `},"findingDispositions":` + dispositions + `}`
	}
	page := func(more string) string {
		return `{"data":{"agentTasksPage":{` + more + `"items":[` + seatOne3901 + `]}}}`
	}
	counted := func(findings, dispositions string) map[string][]string {
		return map[string][]string{"PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {seatPage3901(false, task(findings, dispositions))}}
	}
	cases := map[string]map[string][]string{
		"build task refused":     {"PRBuildTask": {refusedReply3901}},
		"build task not shown":   {"PRBuildTask": {`{"data":{"agentTask":null}}`}},
		"list refused":           {"PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {refusedReply3901}},
		"second page refused":    {"PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {seatPage3901(true, seatOne3901), refusedReply3901}},
		"no page object":         {"PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {`{"data":{"agentTasksPage":null}}`}},
		"no items":               {"PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {`{"data":{"agentTasksPage":{"total":1,"hasMore":false,"items":null}}}`}},
		"empty page, more left":  {"PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {seatPage3901(true)}},
		"null item":              {"PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {seatPage3901(false, "null")}},
		"a task with no result":  {"PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {seatPage3901(false, noResult)}},
		"never ends":             {"PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {seatPage3901(true, seatOne3901)}},
		"no findings total":      counted(`{}`, `{"total":0}`),
		"null findings total":    counted(`{"total":null}`, `{"total":0}`),
		"no dispositions total":  counted(`{"total":2}`, `{}`),
		"null dispositions":      counted(`{"total":2}`, `{"total":null}`),
		"no hasMore":             {"PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {page("")}},
		"null hasMore":           {"PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {page(`"hasMore":null,`)}},
		"build task without id":  {"PRBuildTask": {`{"data":{"agentTask":{"appId":"app-id"}}}`}, "PRUndisposedSeats": {noneReply3901}},
		"build task without app": {"PRBuildTask": {`{"data":{"agentTask":{"id":"build-id"}}}`}, "PRUndisposedSeats": {noneReply3901}},
	}
	for name, extra := range cases {
		for _, verb := range []string{"readiness", "ready"} {
			t.Run(verb+" "+name, func(t *testing.T) {
				replies := map[string][]string{"PRReadiness": {readyReply3901}, "PRReady": {receiptReply3901}}
				for k, v := range extra {
					replies[k] = v
				}
				args := readinessArgs3901
				verdictLine := "READY  head "
				if verb == "ready" {
					args = readyArgs3901
					verdictLine = "AT0.7 build-id (STARTED)"
				}
				got := runPR3901(t, replies, args()...)
				if got.err != nil {
					t.Fatalf("exit changed: %v", got.err)
				}
				lines := noticeLines3901(got.out)
				if !strings.HasPrefix(got.out, verdictLine) || len(lines) != 1 || !strings.Contains(lines[0], "could not be counted") ||
					strings.Contains(lines[0], "0 seat findings") {
					t.Fatalf("out: %q", got.out)
				}
				got = runPR3901(t, replies, args("--json")...)
				if got.err != nil {
					t.Fatalf("exit changed: %v", got.err)
				}
				v, ok := undisposed3901(t, got.out).(map[string]any)
				if !ok || v["count"] != nil || !reflect.DeepEqual(v["tasks"], []any{}) {
					t.Fatalf("json: %s", got.out)
				}
				if reason, _ := v["unavailable"].(string); reason == "" {
					t.Fatalf("no reason: %s", got.out)
				}
			})
		}
	}
}

// The other write verbs keep their receipt shape.
func TestPRFreezeReceiptHasNoFindingsKey3901(t *testing.T) {
	reply := strings.Replace(receiptReply3901, "recordReadyCall", "freezePullRequestHead", 1)
	got := runPR3901(t, map[string][]string{"PRFreeze": {reply}}, "freeze", "AT0.7", prHead1664, "--json")
	if got.err != nil {
		t.Fatal(got.err)
	}
	if strings.Contains(got.out, "undisposedFindings") || len(got.calls) != 1 {
		t.Fatalf("%s %v", got.out, got.calls)
	}
}

// A task whose findings were all disposed between the list's filter and its totals is not named.
func TestPRReadinessSkipsATaskDisposedMeanwhile3901(t *testing.T) {
	done := `{"id":"s3","handle":"AT0.7.3","result":{"findings":{"total":2}},"findingDispositions":{"total":2}}`
	one := `{"id":"s4","handle":"AT0.7.4","result":{"findings":{"total":1}},"findingDispositions":{"total":0}}`
	replies := map[string][]string{"PRReadiness": {readyReply3901}, "PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {seatPage3901(false, done, one)}}
	got := runPR3901(t, replies, readinessArgs3901()...)
	lines := noticeLines3901(got.out)
	if got.err != nil || len(lines) != 1 || !strings.Contains(lines[0], "1 seat finding has no disposition, on AT0.7.4 ") || strings.Contains(got.out, "AT0.7.3") {
		t.Fatalf("%v %q", got.err, got.out)
	}
}

// An empty page that claims more remain cannot advance: it is refused at once, not asked again.
func TestPRReadinessDoesNotRepeatAnEmptyPage3901(t *testing.T) {
	replies := map[string][]string{"PRReadiness": {readyReply3901}, "PRBuildTask": {buildReply3901}, "PRUndisposedSeats": {seatPage3901(true)}}
	got := runPR3901(t, replies, readinessArgs3901()...)
	if got.err != nil || len(got.calls["PRUndisposedSeats"]) != 1 {
		t.Fatalf("%v %d requests", got.err, len(got.calls["PRUndisposedSeats"]))
	}
}

// A refused ready call records nothing, so it reads no findings.
func TestPRRefusedReadyReadsNoFindings3901(t *testing.T) {
	got := runPR3901(t, map[string][]string{"PRReady": {refusedReply3901}}, readyArgs3901()...)
	if got.err == nil || len(got.calls) != 1 || len(noticeLines3901(got.out)) != 0 {
		t.Fatalf("%v %v %q", got.err, got.calls, got.out)
	}
}
