package cmd

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

// cli#4234 (companion of hadron-server#7430): a session may now carry an agentId and no worker, and the server's
// Session type offers the id only. Both `team session list` tables must say that such a row is an agent and which
// one: the plain table printed the raw id in WORKER with nothing saying it was an agent, and the provenance table
// (--pr, --issue, --commit, --branch) printed a dash. The agent is looked up (agent(ref:), its own narrow operation
// SessionAgentLabel) only for the human table, once per distinct agent, and a caller who cannot read it still gets
// the row, with the raw id. A row with a worker, and one whose worker the caller cannot read, print as before.

const (
	agentOnlyScout4234 = `{"id":"s-agent","agentId":"agt-scout","workerId":null,
	"worker":null,"userId":"u-holger","type":"DEVELOPER",
	"repo":"amalitlab/hadron-cli","branch":null,"prNumber":null,
	"startedAt":"2026-08-12T09:00:00Z","endedAt":null,"host":"mac1","tool":"claude-code",
	"transcriptPath":null,"llmModel":null}`
	// The same agent again (a second session), and a different agent.
	agentOnlyScoutAgain4234 = `{"id":"s-agent2","agentId":"agt-scout","workerId":null,
	"worker":null,"userId":"u-holger","type":"DEVELOPER",
	"repo":"amalitlab/hadron-cli","branch":null,"prNumber":null,
	"startedAt":"2026-08-12T08:00:00Z","endedAt":null,"host":"mac1","tool":"claude-code",
	"transcriptPath":null,"llmModel":null}`
	agentOnlyOther4234 = `{"id":"s-agent3","agentId":"agt-other","workerId":null,
	"worker":null,"userId":"u-holger","type":"DEVELOPER",
	"repo":"amalitlab/hadron-cli","branch":null,"prNumber":null,
	"startedAt":"2026-08-12T07:00:00Z","endedAt":null,"host":"mac1","tool":"claude-code",
	"transcriptPath":null,"llmModel":null}`
	// A worker the caller cannot read: the id survives, the nested worker does not.
	unreadableWorker4234 = `{"id":"s-hidden","agentId":"agt1","workerId":"wkr-hidden",
	"worker":null,"userId":"u-holger","type":"DEVELOPER",
	"repo":"amalitlab/hadron-cli","branch":null,"prNumber":null,
	"startedAt":"2026-08-12T06:00:00Z","endedAt":null,"host":"mac1","tool":"claude-code",
	"transcriptPath":null,"llmModel":null}`

	scoutLabel4234 = `{"data":{"agent":{"id":"agt-scout","urn":"hrn:agent:acme.com:scout"}}}`
	otherLabel4234 = `{"data":{"agent":{"id":"agt-other","urn":"hrn:agent:acme.com:other"}}}`
)

// run4234 runs argv against a server that answers by operation and counts the requests of each.
func run4234(t *testing.T, responses map[string]string, argv ...string) (out string, calls map[string]int, err error) {
	t.Helper()
	teamGitDir(t)
	var mu sync.Mutex
	calls = map[string]int{}
	gql, _ := captureGraphQLFunc(t, func(op string) string {
		mu.Lock()
		calls[op]++
		mu.Unlock()
		return responses[op]
	})
	f, w := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(argv, "--server", gql.URL))
	err = root.Execute()
	return w.String(), calls, err
}

// plainList4234 is the standard answers of a plain `team session list` over the given session rows.
func plainList4234(items ...string) map[string]string {
	return sessionRenderStubs(map[string]string{
		"TeamSessionsPage":  `{"data":{"sessionsPage":{"total":` + itoa4234(len(items)) + `,"hasMore":false,"items":[` + strings.Join(items, ",") + `]}}}`,
		"SessionAgentLabel": scoutLabel4234,
	})
}

func itoa4234(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func rowWith4234(t *testing.T, out, sessionID string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, sessionID) {
			return line
		}
	}
	t.Fatalf("no row for %s:\n%s", sessionID, out)
	return ""
}

// The plain table names the agent and says it is one; the id is no longer the WORKER cell's whole content.
func TestSessionListAgentOnlyRowNamesTheAgent4234(t *testing.T) {
	out, _, err := run4234(t, plainList4234(agentOnlyScout4234), "team", "session", "list")
	if err != nil {
		t.Fatal(err)
	}
	row := rowWith4234(t, out, "s-agent")
	if !strings.Contains(row, "agent:hrn:agent:acme.com:scout") {
		t.Errorf("an agent-only row does not name its agent as one:\n%s", row)
	}
	if strings.Contains(row, "agt-scout") {
		t.Errorf("the raw id is shown although the agent was readable:\n%s", row)
	}
}

// One lookup per distinct agent, not one per row.
func TestSessionListLooksUpEachAgentOnce4234(t *testing.T) {
	r := plainList4234(agentOnlyScout4234, agentOnlyScoutAgain4234, agentOnlyOther4234)
	r["SessionAgentLabel"] = scoutLabel4234
	out, calls, err := run4234(t, r, "team", "session", "list")
	if err != nil {
		t.Fatal(err)
	}
	if calls["SessionAgentLabel"] != 2 {
		t.Errorf("agent lookups = %d for three rows of two agents, want 2", calls["SessionAgentLabel"])
	}
	for _, id := range []string{"s-agent", "s-agent2", "s-agent3"} {
		if !strings.Contains(rowWith4234(t, out, id), "agent:") {
			t.Errorf("row %s does not say it is an agent:\n%s", id, out)
		}
	}
}

// A caller who cannot read the agent gets null: the row still lists, with the raw id, and still says agent.
func TestSessionListAgentOnlyRowWithUnreadableAgentKeepsTheID4234(t *testing.T) {
	for name, answer := range map[string]string{
		"null (unreadable or absent)": `{"data":{"agent":null}}`,
		"a refusal":                   `{"data":null,"errors":[{"message":"nope","extensions":{"code":"FORBIDDEN"}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := plainList4234(agentOnlyScout4234)
			r["SessionAgentLabel"] = answer
			out, _, err := run4234(t, r, "team", "session", "list")
			if err != nil {
				t.Fatalf("an unreadable agent must not fail the listing: %v", err)
			}
			row := rowWith4234(t, out, "s-agent")
			if !strings.Contains(row, "agent:agt-scout") {
				t.Errorf("the row lacks the raw id marked as an agent:\n%s", row)
			}
		})
	}
}

// --json never looks an agent up and keeps its fields and values.
func TestSessionListJSONLooksUpNoAgentAndKeepsItsShape4234(t *testing.T) {
	out, calls, err := run4234(t, plainList4234(agentOnlyScout4234), "team", "session", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if calls["SessionAgentLabel"] != 0 {
		t.Errorf("--json made %d agent lookups, want none", calls["SessionAgentLabel"])
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 {
		t.Fatalf("%v\n%s", err, out)
	}
	r := rows[0]
	if r["agentId"] != "agt-scout" || r["workerId"] != nil || r["workerName"] != nil || r["workerRole"] != nil {
		t.Errorf("the --json row changed: %v", r)
	}
}

// Rows with a worker, and a row whose worker the caller cannot read, print as they do today, and ask for no agent.
func TestSessionListWorkerRowsAreUnchangedAndAskForNoAgent4234(t *testing.T) {
	out, calls, err := run4234(t, plainList4234(activeSessionJSON, unreadableWorker4234), "team", "session", "list")
	if err != nil {
		t.Fatal(err)
	}
	if calls["SessionAgentLabel"] != 0 {
		t.Errorf("worker rows made %d agent lookups, want none", calls["SessionAgentLabel"])
	}
	if row := rowWith4234(t, out, "s-old"); !strings.Contains(row, "Iris") || strings.Contains(row, "agent:") {
		t.Errorf("a worker row changed:\n%s", row)
	}
	if row := rowWith4234(t, out, "s-hidden"); !strings.Contains(row, "wkr-hidden") || strings.Contains(row, "agent:") {
		t.Errorf("a row with an unreadable worker changed (it shows the worker id as before):\n%s", row)
	}
}

// ---- the provenance table (--pr, --issue, --commit, --branch) ---------------

func provenance4234(session string, workItemWorker string) map[string]string {
	return provenanceFor4284("s-agent", session, workItemWorker)
}

// provenanceFor4284 is provenance4234 for a session whose id is sessionID: the work item names it, so a case keeps
// its own session id instead of rewriting the fixture's (cli#4284).
func provenanceFor4284(sessionID, session string, workItemWorker string) map[string]string {
	r := sessionRenderStubs(map[string]string{
		"TeamWorkItems": `{"data":{"teamWorkItems":{"total":1,"items":[
			{"nodeId":"w1","sessionId":"` + sessionID + `","workerId":` + workItemWorker + `,"workerName":null,"tool":"github",
			 "kind":"pr","ref":"amalitlab/hadron-cli#371","action":"opened",
			 "at":"2026-08-13T10:00:00Z","detail":null}]}}}`,
		"GetTeamSession":    `{"data":{"session":` + session + `}}`,
		"TeamMemoryApp":     `{"data":{"memory":{"id":"m1","appId":"capp100000000000000000000"}}}`,
		"SessionAgentLabel": scoutLabel4234,
	})
	return r
}

var provenanceArgs4234 = []string{"team", "session", "list", "--pr", "amalitlab/hadron-cli#371", "-m", "hrn:mem:acme.com:eng-team"}

func TestSessionProvenanceAgentOnlyRowNamesTheAgent4234(t *testing.T) {
	out, calls, err := run4234(t, provenance4234(agentOnlyScout4234, "null"), provenanceArgs4234...)
	if err != nil {
		t.Fatal(err)
	}
	if row := rowWith4234(t, out, "s-agent"); !strings.Contains(row, "agent:hrn:agent:acme.com:scout") {
		t.Errorf("the provenance row does not name its agent:\n%s", out)
	}
	if calls["SessionAgentLabel"] != 1 {
		t.Errorf("agent lookups = %d, want 1", calls["SessionAgentLabel"])
	}
	// Unreadable agent: the row stays, with the raw id marked as an agent.
	r := provenance4234(agentOnlyScout4234, "null")
	r["SessionAgentLabel"] = `{"data":{"agent":null}}`
	out, _, err = run4234(t, r, provenanceArgs4234...)
	if err != nil {
		t.Fatalf("an unreadable agent failed the provenance read: %v", err)
	}
	if row := rowWith4234(t, out, "s-agent"); !strings.Contains(row, "agent:agt-scout") {
		t.Errorf("the unreadable-agent provenance row lacks the raw id:\n%s", out)
	}
}

func TestSessionProvenanceJSONLooksUpNoAgent4234(t *testing.T) {
	_, calls, err := run4234(t, provenance4234(agentOnlyScout4234, "null"), append(provenanceArgs4234, "--json")...)
	if err != nil {
		t.Fatal(err)
	}
	if calls["SessionAgentLabel"] != 0 {
		t.Errorf("--json made %d agent lookups, want none", calls["SessionAgentLabel"])
	}
}

// A provenance row with a worker, or whose worker is unreadable, is what it was.
func TestSessionProvenanceWorkerRowsAreUnchanged4234(t *testing.T) {
	out, calls, err := run4234(t, provenance4234(strings.ReplaceAll(activeSessionJSON, "s-old", "s-agent"), `"wkr1"`), provenanceArgs4234...)
	if err != nil {
		t.Fatal(err)
	}
	if calls["SessionAgentLabel"] != 0 {
		t.Errorf("a worker row made %d agent lookups", calls["SessionAgentLabel"])
	}
	if row := rowWith4234(t, out, "s-agent"); !strings.Contains(row, "Iris") || strings.Contains(row, "agent:") {
		t.Errorf("a worker row changed:\n%s", row)
	}
}

// ---- the help ----------------------------------------------------------------

func TestSessionListHelpSaysAnAgentOnlySessionExists4234(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "list", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := strings.Join(strings.Fields(out.String()), " ")
	for name, want := range map[string]string{
		"a session may have an agent and no worker": "A session may have an agent and no worker.",
		"what the row shows":                        "Its WORKER cell reads agent:<URN>, or agent:<id> when you cannot read the agent",
		"one word":                                  "(one word, so a script can split the table on whitespace)",
		"a failed lookup warns":                     "prints one warning on stderr naming the kind of failure",
		"--json is the ids":                         "--json keeps agentId and a null workerId and looks nothing up",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("%s: help lacks %q:\n%s", name, want, out.String())
		}
	}
}
