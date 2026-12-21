package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// cli#4271: the follow-ups of the #4269 review. Pinned here: an empty worker name prints a dash in both tables; a
// provenance row with an unreadable worker prints a dash, not the raw id; the cell is one word (agent:<URN>); a
// lookup that fails for a reason other than an unreadable agent warns once, naming the failure KIND only; each agent
// gets its own label; one mixed table; and the provenance table through each of its flags.

const (
	emptyNameWorker4271 = `{"id":"s-empty","agentId":"agt1","workerId":"wkr-empty",
	"worker":{"id":"wkr-empty","name":"","role":"backend-engineer"},"userId":"u-holger","type":"DEVELOPER",
	"repo":"amalitlab/hadron-cli","branch":null,"prNumber":null,
	"startedAt":"2026-08-12T05:00:00Z","endedAt":null,"host":"mac1","tool":"claude-code",
	"transcriptPath":null,"llmModel":null}`
)

// agentServer4271 answers by operation; SessionAgentLabel is answered per agent id from labels (status and body),
// and every request's operation and variables are recorded.
type agentServer4271 struct {
	mu     sync.Mutex
	lookup []string
}

func (a *agentServer4271) run(t *testing.T, base map[string]string, labels map[string]struct {
	Status int
	Body   string
}, argv ...string) (out, errOut string, err error) {
	t.Helper()
	teamGitDir(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		var body struct {
			OperationName string `json:"operationName"`
			Variables     struct {
				Ref string `json:"ref"`
			} `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.OperationName == "SessionAgentLabel" {
			a.mu.Lock()
			a.lookup = append(a.lookup, body.Variables.Ref)
			a.mu.Unlock()
			l, ok := labels[body.Variables.Ref]
			if !ok {
				l = struct {
					Status int
					Body   string
				}{200, `{"data":{"agent":null}}`}
			}
			w.WriteHeader(l.Status)
			_, _ = w.Write([]byte(l.Body))
			return
		}
		_, _ = w.Write([]byte(base[body.OperationName]))
	}))
	t.Cleanup(srv.Close)
	f, w := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(argv, "--server", srv.URL))
	err = root.Execute()
	return w.String(), f.IOStreams.ErrOut.(*strings.Builder).String(), err
}

type label4271 = struct {
	Status int
	Body   string
}

func page4271(items ...string) map[string]string {
	return plainList4234(items...)
}

// An empty (not absent) worker name is a dash in the plain table, as it was before #4234 (acceptance 4).
func TestSessionListEmptyWorkerNameIsADash4271(t *testing.T) {
	var a agentServer4271
	out, _, err := a.run(t, page4271(emptyNameWorker4271), nil, "team", "session", "list")
	if err != nil {
		t.Fatal(err)
	}
	row := rowWith4271(t, out, "s-empty")
	if f := strings.Fields(row); len(f) == 0 || f[0] != "—" {
		t.Errorf("an empty worker name must print a dash in the WORKER cell:\n%s", row)
	}
	if len(a.lookup) != 0 {
		t.Errorf("a row with a worker looked up %v", a.lookup)
	}
}

func rowWith4271(t *testing.T, out, id string) string {
	t.Helper()
	return rowWith4234(t, out, id)
}

// The provenance table prints a dash, not the raw id, for a row whose worker the caller cannot read (a mutant that
// turned the id fallback on in that table survived #4269's tests), and for an empty name; through --pr and --issue.
func TestSessionProvenanceUnreadableAndEmptyWorkerPrintADash4271(t *testing.T) {
	for _, flag := range []string{"--pr", "--issue"} {
		for name, sess := range map[string]string{"unreadable worker": unreadableWorker4234, "empty name": emptyNameWorker4271} {
			t.Run(flag+" "+name, func(t *testing.T) {
				var a agentServer4271
				id := "s-hidden"
				if name == "empty name" {
					id = "s-empty"
				}
				r := provenance4234(strings.ReplaceAll(sess, id, "s-agent"), `"wkr-hidden"`)
				args := []string{"team", "session", "list", flag, "amalitlab/hadron-cli#371", "-m", "hrn:mem:acme.com:eng-team"}
				out, _, err := a.run(t, r, nil, args...)
				if err != nil {
					t.Fatal(err)
				}
				row := rowWith4271(t, out, "s-agent")
				if strings.Contains(row, "wkr-hidden") || strings.Contains(row, "wkr-empty") || strings.Contains(row, "agt1") {
					t.Errorf("the provenance row shows a raw id:\n%s", row)
				}
				if f := strings.Fields(row); len(f) == 0 || f[0] != "—" {
					t.Errorf("the provenance row's WORKER cell is not a dash:\n%s", row)
				}
			})
		}
	}
}

// The cell is one word, so splitting the table on whitespace keeps it whole, and each agent keeps its own label.
func TestSessionListAgentCellIsOneWordAndEachAgentHasItsOwn4271(t *testing.T) {
	var a agentServer4271
	labels := map[string]label4271{
		"agt-scout": {200, scoutLabel4234},
		"agt-other": {200, otherLabel4234},
	}
	out, _, err := a.run(t, page4271(agentOnlyScout4234, agentOnlyScoutAgain4234, agentOnlyOther4234), labels, "team", "session", "list")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"s-agent":  "agent:hrn:agent:acme.com:scout",
		"s-agent2": "agent:hrn:agent:acme.com:scout",
		"s-agent3": "agent:hrn:agent:acme.com:other",
	}
	for id, cell := range want {
		fields := strings.Fields(rowWith4271(t, out, id))
		if len(fields) == 0 || fields[0] != cell {
			t.Errorf("row %s: first field = %v, want %q", id, fields, cell)
		}
	}
	if len(a.lookup) != 2 {
		t.Errorf("lookups = %v, want one per distinct agent", a.lookup)
	}
}

// A lookup that fails for a reason other than an unreadable agent warns ONCE on stderr, naming the kind of failure
// only (never whether the agent exists), and the rows still list with the raw id. An unreadable agent (null, or a
// FORBIDDEN refusal) warns nothing.
func TestSessionListAgentLookupFailureWarnsWithItsKindOnly4271(t *testing.T) {
	cases := map[string]struct {
		label   label4271
		warning string
	}{
		"credentials rejected": {label4271{200, `{"data":null,"errors":[{"message":"bad token","extensions":{"code":"UNAUTHENTICATED"}}]}`}, "credentials rejected"},
		"server fault":         {label4271{502, `bad gateway`}, "server unavailable"},
		"null (unreadable)":    {label4271{200, `{"data":{"agent":null}}`}, ""},
		"a refusal":            {label4271{200, `{"data":null,"errors":[{"message":"nope","extensions":{"code":"FORBIDDEN"}}]}`}, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var a agentServer4271
			labels := map[string]label4271{"agt-scout": c.label, "agt-other": c.label}
			out, errOut, err := a.run(t, page4271(agentOnlyScout4234, agentOnlyOther4234), labels, "team", "session", "list")
			if err != nil {
				t.Fatalf("a failed lookup must not fail the listing: %v", err)
			}
			for id, raw := range map[string]string{"s-agent": "agent:agt-scout", "s-agent3": "agent:agt-other"} {
				if row := rowWith4271(t, out, id); !strings.Contains(row, raw) {
					t.Errorf("row %s lacks the raw id %q:\n%s", id, raw, row)
				}
			}
			if c.warning == "" {
				if errOut != "" {
					t.Errorf("an unreadable agent warned: %q", errOut)
				}
				return
			}
			if n := strings.Count(errOut, "warning:"); n != 1 || !strings.Contains(errOut, "("+c.warning+")") {
				t.Errorf("want one warning naming %q, got %q", c.warning, errOut)
			}
			for _, oracle := range []string{"exist", "not found", "unknown agent", "no such", "agt-scout", "agt-other"} {
				if strings.Contains(errOut, oracle) {
					t.Errorf("the warning says %q, which hints at whether the agent exists: %q", oracle, errOut)
				}
			}
		})
	}
}

// One table with every kind of row: each prints what it printed before, and the agent-only one is the only lookup.
func TestSessionListMixedRows4271(t *testing.T) {
	var a agentServer4271
	out, errOut, err := a.run(t, page4271(activeSessionJSON, agentOnlyScout4234, unreadableWorker4234, emptyNameWorker4271),
		map[string]label4271{"agt-scout": {200, scoutLabel4234}}, "team", "session", "list")
	if err != nil {
		t.Fatal(err)
	}
	if errOut != "" {
		t.Errorf("stderr = %q", errOut)
	}
	for id, cell := range map[string]string{"s-old": "Iris", "s-agent": "agent:hrn:agent:acme.com:scout", "s-hidden": "wkr-hidden", "s-empty": "—"} {
		if f := strings.Fields(rowWith4271(t, out, id)); len(f) == 0 || f[0] != cell {
			t.Errorf("row %s: WORKER = %v, want %q", id, f, cell)
		}
	}
	if len(a.lookup) != 1 || a.lookup[0] != "agt-scout" {
		t.Errorf("lookups = %v, want only agt-scout", a.lookup)
	}
}

// The provenance table through --issue names an agent-only row's agent too (#4269 pinned --pr only).
func TestSessionProvenanceIssueNamesTheAgent4271(t *testing.T) {
	var a agentServer4271
	args := []string{"team", "session", "list", "--issue", "amalitlab/hadron-cli#371", "-m", "hrn:mem:acme.com:eng-team"}
	out, _, err := a.run(t, provenance4234(agentOnlyScout4234, "null"), map[string]label4271{"agt-scout": {200, scoutLabel4234}}, args...)
	if err != nil {
		t.Fatal(err)
	}
	if row := rowWith4271(t, out, "s-agent"); !strings.Contains(row, "agent:hrn:agent:acme.com:scout") {
		t.Errorf("the --issue row does not name its agent:\n%s", row)
	}
}
