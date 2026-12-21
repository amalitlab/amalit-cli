package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

const tickerID3944 = "cticker000000000000000000"

var eventTicker3944 = strings.TrimSuffix(tickerFixture, "}") + `,"eventReasons":["task:finished"],"eventTag":"ops","eventAssigneeRole":null}`

type call3944 struct {
	op, query string
	vars      map[string]any
}

// server3944 answers by operation. old names "Type.field" pairs the server does
// not have: a document that selects one is refused at validation, as graphql-js
// words it, and nothing else of it is answered.
func server3944(t *testing.T, old []string, responses map[string]string) (string, *[]call3944) {
	t.Helper()
	calls := &[]call3944{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"capabilities":[]}`)
			return
		}
		var body struct {
			OperationName string         `json:"operationName"`
			Query         string         `json:"query"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		*calls = append(*calls, call3944{body.OperationName, body.Query, body.Variables})
		var errs []string
		for _, f := range old {
			typ, name, _ := strings.Cut(f, ".")
			if regexp.MustCompile(`\b` + name + `\b`).MatchString(body.Query) {
				msg, _ := json.Marshal(`Cannot query field "` + name + `" on type "` + typ + `".`)
				errs = append(errs, `{"message":`+string(msg)+`,"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`)
			}
		}
		if len(errs) > 0 {
			_, _ = io.WriteString(w, `{"errors":[`+strings.Join(errs, ",")+`]}`)
			return
		}
		resp, ok := responses[body.OperationName]
		if !ok {
			t.Errorf("unexpected operation %s", body.OperationName)
			resp = `{"data":null}`
		}
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, calls
}

var oldTicker3944 = []string{"Ticker.eventReasons", "Ticker.eventTag", "Ticker.eventAssigneeRole"}

func run3944(t *testing.T, url string, args ...string) (string, error) {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(args, "--server", url))
	err := root.Execute()
	return out.String(), err
}

func TestTickerEventFlagsWire3944(t *testing.T) {
	update := `{"data":{"updateTicker":` + eventTicker3944 + `}}`
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--event-reasons", "task:finished, assignment:matched"}, `{"eventReasons":["task:finished","assignment:matched"]}`},
		{[]string{"--clear-event-reasons"}, `{"eventReasons":[]}`},
		{[]string{"--event-tag", "ops"}, `{"eventTag":"ops"}`},
		{[]string{"--clear-event-tag"}, `{"clearEventTag":true}`},
		{[]string{"--event-assignee-role", "qa"}, `{"eventAssigneeRole":"qa"}`},
		{[]string{"--clear-event-assignee-role"}, `{"clearEventAssigneeRole":true}`},
		{[]string{"--enabled=false"}, `{"enabled":false}`},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			url, calls := server3944(t, nil, map[string]string{"UpdateTicker": update})
			if _, err := run3944(t, url, append([]string{"ticker", "update", tickerID3944}, c.args...)...); err != nil {
				t.Fatal(err)
			}
			got, _ := json.Marshal((*calls)[len(*calls)-1].vars["input"])
			if string(got) != c.want {
				t.Fatalf("input %s, want %s", got, c.want)
			}
		})
	}
}

func TestTickerCreateEventFieldsAndRead3944(t *testing.T) {
	url, calls := server3944(t, nil, map[string]string{"CreateTicker": `{"data":{"createTicker":` + eventTicker3944 + `}}`})
	out, err := run3944(t, url, "ticker", "create", "--app", "acme.com:ops", "--name", "n", "--cadence-seconds", "600",
		"--event-reasons", "task:finished", "--event-tag", "ops", "--event-assignee-role", "qa", "--json")
	if err != nil {
		t.Fatal(err)
	}
	in, _ := json.Marshal((*calls)[0].vars["input"])
	for _, want := range []string{`"eventReasons":["task:finished"]`, `"eventTag":"ops"`, `"eventAssigneeRole":"qa"`} {
		if !strings.Contains(string(in), want) {
			t.Errorf("input %s lacks %s", in, want)
		}
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	role, present := got["eventAssigneeRole"]
	if got["eventTag"] != "ops" || !present || role != nil {
		t.Fatalf("json %s", out)
	}
}

func TestTickerEventReasonsInText3944(t *testing.T) {
	url, _ := server3944(t, nil, map[string]string{"UpdateTicker": `{"data":{"updateTicker":` + eventTicker3944 + `}}`})
	out, err := run3944(t, url, "ticker", "update", tickerID3944, "--enabled")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "event reasons task:finished · event tag ops · event assignee role none") {
		t.Fatal(out)
	}
}

func TestTickerOldServer3944(t *testing.T) {
	update := map[string]string{"UpdateTicker": `{"data":{"updateTicker":` + tickerFixture + `}}`}
	t.Run("a write without event flags still works and omits the keys", func(t *testing.T) {
		url, calls := server3944(t, oldTicker3944, update)
		out, err := run3944(t, url, "ticker", "update", tickerID3944, "--enabled", "--json")
		if err != nil {
			t.Fatal(err)
		}
		if len(*calls) != 2 || strings.Contains(out, "eventReasons") || strings.Contains((*calls)[1].query, "eventTag") {
			t.Fatalf("calls %d, out %s", len(*calls), out)
		}
	})
	t.Run("a write with an event flag is refused plainly and not resent", func(t *testing.T) {
		url, calls := server3944(t, oldTicker3944, update)
		_, err := run3944(t, url, "ticker", "update", tickerID3944, "--event-tag", "ops")
		if err == nil || exitCodeFor(err) != 2 || !strings.Contains(err.Error(), "does not support ticker event reasons") || len(*calls) != 1 {
			t.Fatalf("err %v, calls %d", err, len(*calls))
		}
	})
}

func TestTickerRefusedEventCodeShowsTheServersWords3944(t *testing.T) {
	url, _ := server3944(t, nil, map[string]string{"UpdateTicker": `{"errors":[{"message":"team.dark is not an event a ticker can name","path":["updateTicker"],"extensions":{"code":"BAD_USER_INPUT"}}]}`})
	_, err := run3944(t, url, "ticker", "update", tickerID3944, "--event-reasons", "task:team.dark")
	if err == nil || exitCodeFor(err) == 0 || !strings.Contains(err.Error(), "team.dark is not an event") {
		t.Fatalf("err %v", err)
	}
}

func TestTickerEmptyEventValuesSendNothing3944(t *testing.T) {
	for _, args := range [][]string{
		{"--event-reasons="}, {"--event-reasons", "task:finished,"}, {"--event-tag="}, {"--event-assignee-role="},
		{"--event-reasons", "task:finished", "--clear-event-reasons"}, {"--clear-event-reasons=false"},
	} {
		url, calls := server3944(t, nil, nil)
		if _, err := run3944(t, url, append([]string{"ticker", "update", tickerID3944}, args...)...); err == nil || exitCodeFor(err) != 2 || len(*calls) != 0 {
			t.Errorf("%v: err %v, calls %d", args, err, len(*calls))
		}
	}
}

const settings3944 = `{"worker":{"id":"w1","name":"iris","urn":"hrn:worker:acme.com:ops:iris"},"mentions":"IMMEDIATE","pausedUntil":null,"subscriptions":[],"effectiveCadenceSeconds":null,"dormant":false`

func TestWakeSettingsOptOuts3944(t *testing.T) {
	get := []string{"team", "wake-settings", "get", "--worker", "hrn:worker:acme.com:ops:iris"}
	optOuts := `,"optOuts":[{"id":"x1","ticker":{"id":"t1","urn":null,"name":"daily"},"createdAt":"2026-12-01T00:00:00Z","endedAt":null,"endedReason":null}]}`
	url, _ := server3944(t, nil, map[string]string{"WorkerWakeSettings": `{"data":{"workerWakeSettings":` + settings3944 + optOuts + `}}`})
	out, err := run3944(t, url, get...)
	if err != nil || !strings.Contains(out, "daily (t1) since 2026-12-01T00:00:00Z") {
		t.Fatalf("%v %s", err, out)
	}
	url, _ = server3944(t, nil, map[string]string{"WorkerWakeSettings": `{"data":{"workerWakeSettings":` + settings3944 + `,"optOuts":[]}}}`})
	if out, err = run3944(t, url, append(get, "--json")...); err != nil || !strings.Contains(out, `"optOuts": []`) {
		t.Fatalf("%v %s", err, out)
	}
	url, calls := server3944(t, []string{"WorkerWakeSettings.optOuts"}, map[string]string{"WorkerWakeSettings": `{"data":{"workerWakeSettings":` + settings3944 + `}}}`})
	out, err = run3944(t, url, append(get, "--json")...)
	if err != nil || strings.Contains(out, "optOuts") || len(*calls) != 2 {
		t.Fatalf("%v calls %d %s", err, len(*calls), out)
	}
}

func dueEventPage3944(extra string) string {
	return `{"data":{"dueWakes":{"status":"OK","withheld":0,"dormant":[],"wakes":[{"proof":"p","worker":{"id":"w1","name":"iris"},"tickText":null,"unread":0,"unreadMentions":0,"anchorAt":"2026-12-01T00:00:00Z","deliverAfter":"2026-12-01T00:00:00Z","busyDeadline":"2026-12-01T00:00:00Z","channels":[],"reasons":[{"kind":"TASK","tickDueAt":null,"ticker":null,"task":{"id":"i1","handle":"AT9","title":"","event":"EVENT"` + extra + `,"chainIndex":0,"eventId":"e1"},"stop":null}]}],"pageInfo":{"hasNextPage":false,"endCursor":null}}}}`
}

func TestDueWakesNameTheEventType3944(t *testing.T) {
	args := []string{"team", "wakes", "due", "--app", "acme.com:ops", "--preview"}
	url, _ := server3944(t, nil, map[string]string{"TeamDueWakesPreview": dueEventPage3944(`,"eventType":"task.finished"`)})
	out, err := run3944(t, url, args...)
	if err != nil || !strings.Contains(out, "AT9 i1 task.finished") {
		t.Fatalf("%v %s", err, out)
	}
	url, calls := server3944(t, []string{"DueTaskReason.eventType"}, map[string]string{"TeamDueWakesPreview": dueEventPage3944("")})
	out, err = run3944(t, url, append(args, "--json")...)
	if err != nil || !strings.Contains(out, `"eventType": null`) {
		t.Fatalf("%v calls %d %s", err, len(*calls), out)
	}
}
