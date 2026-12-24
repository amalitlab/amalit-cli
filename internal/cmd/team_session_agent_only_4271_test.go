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
	// sessions, when set, answers GetTeamSession per session id (the provenance table reads one session per work
	// item); a session it does not name falls back to the base answer.
	sessions map[string]string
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
				ID  string `json:"id"`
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
		if body.OperationName == "GetTeamSession" {
			if sess, ok := a.sessions[body.Variables.ID]; ok {
				_, _ = w.Write([]byte(`{"data":{"session":` + sess + `}}`))
				return
			}
		}
		_, _ = w.Write([]byte(base[body.OperationName]))
	}))
	t.Cleanup(srv.Close)
	f, w := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(argv, "--server", srv.URL))
	err = root.Execute()
	errBuf, ok := f.IOStreams.ErrOut.(*strings.Builder)
	if !ok {
		t.Fatalf("testFactory's ErrOut is %T, not a *strings.Builder", f.IOStreams.ErrOut)
	}
	return w.String(), errBuf.String(), err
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
	row := rowWith4234(t, out, "s-empty")
	if f := strings.Fields(row); len(f) == 0 || f[0] != "—" {
		t.Errorf("an empty worker name must print a dash in the WORKER cell:\n%s", row)
	}
	if len(a.lookup) != 0 {
		t.Errorf("a row with a worker looked up %v", a.lookup)
	}
}

// The provenance table prints a dash, not the raw id, for a row whose worker the caller cannot read (a mutant that
// turned the id fallback on in that table survived #4269's tests), and for an empty name; through each of its four
// flags (cli#4284: --commit and --branch were not pinned).
func TestSessionProvenanceUnreadableAndEmptyWorkerPrintADash4271(t *testing.T) {
	flags := map[string]string{"--pr": "amalitlab/hadron-cli#371", "--issue": "amalitlab/hadron-cli#371", "--commit": "amalitlab/hadron-cli@0123456789abcdef", "--branch": "amalitlab/hadron-cli:main"}
	rows := map[string]struct{ id, session string }{
		"unreadable worker": {sessionID4368(t, unreadableWorker4234), unreadableWorker4234},
		"empty name":        {sessionID4368(t, emptyNameWorker4271), emptyNameWorker4271},
	}
	for flag, ref := range flags {
		for name, sess := range rows {
			t.Run(flag+" "+name, func(t *testing.T) {
				var a agentServer4271
				r := provenanceFor4284(sess.id, sess.session, `"wkr-hidden"`)
				args := []string{"team", "session", "list", flag, ref, "-m", "hrn:mem:acme.com:eng-team"}
				out, _, err := a.run(t, r, nil, args...)
				if err != nil {
					t.Fatal(err)
				}
				row := rowWith4234(t, out, sess.id)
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
		fields := strings.Fields(rowWith4234(t, out, id))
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
		"not found":            {label4271{200, `{"data":null,"errors":[{"message":"nope","extensions":{"code":"NOT_FOUND"}}]}`}, ""},
		"any other failure":    {label4271{200, `{"data":null,"errors":[{"message":"odd","extensions":{"code":"SOMETHING_ELSE"}}]}`}, "request failed"},
		// A bare HTTP status has no typed answer from the server (cli#4284): a 403 shows nothing about the agent and
		// warns; a 404 maps to not-found and stays silent, as it does today.
		"a bare 403": {label4271{403, `forbidden`}, "request failed"},
		// A 5xx with no GraphQL error body is "server unavailable" (and stops the table); one that carries a GraphQL
		// error body is "request failed" (cli#4284: the comment on sessionAgentLabeller says which).
		"a plain 500":       {label4271{500, `x`}, "server unavailable"},
		"a plain 503":       {label4271{503, `x`}, "server unavailable"},
		"a 500 with errors": {label4271{500, `{"errors":[{"message":"boom"}]}`}, "request failed"},
		"a bare 404":        {label4271{404, `not here`}, ""},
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
				if row := rowWith4234(t, out, id); !strings.Contains(row, raw) {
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
		if f := strings.Fields(rowWith4234(t, out, id)); len(f) == 0 || f[0] != cell {
			t.Errorf("row %s: WORKER = %v, want %q", id, f, cell)
		}
	}
	if len(a.lookup) != 1 || a.lookup[0] != "agt-scout" {
		t.Errorf("lookups = %v, want only agt-scout", a.lookup)
	}
}

// The provenance table names an agent-only row's agent through each of its four flags (#4269 pinned --pr only;
// cli#4271 added --issue; cli#4284 the other two).
func TestSessionProvenanceNamesTheAgentThroughEveryFlag4271(t *testing.T) {
	for flag, ref := range map[string]string{"--pr": "amalitlab/hadron-cli#371", "--issue": "amalitlab/hadron-cli#371", "--commit": "amalitlab/hadron-cli@0123456789abcdef", "--branch": "amalitlab/hadron-cli:main"} {
		t.Run(flag, func(t *testing.T) {
			var a agentServer4271
			args := []string{"team", "session", "list", flag, ref, "-m", "hrn:mem:acme.com:eng-team"}
			out, _, err := a.run(t, provenance4234(agentOnlyScout4234, "null"), map[string]label4271{"agt-scout": {200, scoutLabel4234}}, args...)
			if err != nil {
				t.Fatal(err)
			}
			if row := rowWith4234(t, out, "s-agent"); !strings.Contains(row, "agent:hrn:agent:acme.com:scout") {
				t.Errorf("the %s row does not name its agent:\n%s", flag, row)
			}
		})
	}
}

// Something the caller may not read answers exactly like something that is missing (cor:api:140:03, no new oracle):
// a null answer, a FORBIDDEN refusal and a NOT_FOUND refusal leave the same row and the same (empty) stderr
// (cli#4284). Compared against each other, not each against a literal, so a change that tells them apart in either
// place fails here.
func TestSessionListUnreadableAgentAnswersAreIndistinguishable4284(t *testing.T) {
	answers := map[string]label4271{
		"null":      {200, `{"data":{"agent":null}}`},
		"forbidden": {200, `{"data":null,"errors":[{"message":"nope","extensions":{"code":"FORBIDDEN"}}]}`},
		"not found": {200, `{"data":null,"errors":[{"message":"nope","extensions":{"code":"NOT_FOUND"}}]}`},
	}
	type result struct{ row, errOut string }
	got := map[string]result{}
	for name, l := range answers {
		var a agentServer4271
		out, errOut, err := a.run(t, page4271(agentOnlyScout4234), map[string]label4271{"agt-scout": l}, "team", "session", "list")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got[name] = result{strings.Join(strings.Fields(rowWith4234(t, out, "s-agent")), " "), errOut}
	}
	for _, name := range []string{"forbidden", "not found"} {
		if got[name] != got["null"] {
			t.Errorf("%s answers %+v, null answers %+v: the two differ", name, got[name], got["null"])
		}
	}
	if got["null"].errOut != "" || !strings.Contains(got["null"].row, "agent:agt-scout") {
		t.Errorf("the unreadable answer is %+v, want the raw id marked as an agent and no stderr", got["null"])
	}
}

// After rejected credentials or an unavailable server, the table stops looking agents up: each further distinct
// agent would make its own failing round trip (cli#4284). It never stops for a failure that is only this agent's
// ("request failed"). The agents not looked up print their raw id and the table still lists.
func TestSessionListStopsLookingUpAfterAFailureThatWillRepeat4284(t *testing.T) {
	const third = `{"id":"s-agent4","agentId":"agt-third","workerId":null,"worker":null,"userId":"u-holger","type":"DEVELOPER",
	"repo":null,"branch":null,"prNumber":null,"startedAt":"2026-08-12T04:00:00Z","endedAt":null,"host":"mac1","tool":"mcp",
	"transcriptPath":null,"llmModel":null}`
	cases := map[string]struct {
		label   label4271
		lookups int
	}{
		"credentials rejected": {label4271{200, `{"data":null,"errors":[{"message":"bad token","extensions":{"code":"UNAUTHENTICATED"}}]}`}, 1},
		"server unavailable":   {label4271{502, `bad gateway`}, 1},
		"request failed":       {label4271{200, `{"data":null,"errors":[{"message":"odd","extensions":{"code":"SOMETHING_ELSE"}}]}`}, 3},
		// A 5xx stops the table only when it carries no GraphQL error body (cli#4368).
		"a plain 500":       {label4271{500, `x`}, 1},
		"a plain 503":       {label4271{503, `x`}, 1},
		"a 500 with errors": {label4271{500, `{"errors":[{"message":"boom"}]}`}, 3},
		"a bare 403":        {label4271{403, `forbidden`}, 3},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var a agentServer4271
			labels := map[string]label4271{"agt-scout": c.label, "agt-other": c.label, "agt-third": c.label}
			out, errOut, err := a.run(t, page4271(agentOnlyScout4234, agentOnlyOther4234, third), labels, "team", "session", "list")
			if err != nil {
				t.Fatalf("a failed lookup must not fail the listing: %v", err)
			}
			if len(a.lookup) != c.lookups {
				t.Errorf("lookups = %v, want %d", a.lookup, c.lookups)
			}
			for id, raw := range map[string]string{"s-agent": "agent:agt-scout", "s-agent3": "agent:agt-other", "s-agent4": "agent:agt-third"} {
				if row := rowWith4234(t, out, id); !strings.Contains(row, raw) {
					t.Errorf("row %s lacks the raw id %q:\n%s", id, raw, row)
				}
			}
			if n := strings.Count(errOut, "warning:"); n != 1 || !strings.Contains(errOut, "show the raw agent id") {
				t.Errorf("want one warning saying the rows it could not name show the raw agent id, got %q", errOut)
			}
		})
	}
}

// agentic-usage says what a script must know about the WORKER cell (cli#4284): the raw id can also mean the lookup
// was not made (the table stopped after a failure that would repeat), and agent:<URN> is split on its FIRST colon only,
// because the URN after it holds colons itself.
func TestAgenticUsageSaysWhatAScriptSplitsOn4284(t *testing.T) {
	// Through the command, so the text is the embedded one and no working directory matters (cli#4368). The wording is
	// pinned on purpose: it is what a script author is told to split on, and the help inventory does not carry prose.
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"agentic-usage"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"agent:<id> cell can also mean the lookup was not made",
		"split an agent:<URN> cell on its first colon only",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("agentic-usage lacks %q", want)
		}
	}
}

// sessionID4368 reads the id out of a session fixture, so a test names the session it uses by what the fixture says.
func sessionID4368(t *testing.T, fixture string) string {
	t.Helper()
	var s struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(fixture), &s); err != nil || s.ID == "" {
		t.Fatalf("a session fixture without an id (%v): %s", err, fixture)
	}
	return s.ID
}

const agentOnlyThird4368 = `{"id":"s-agent4","agentId":"agt-third","workerId":null,"worker":null,"userId":"u-holger","type":"DEVELOPER",
	"repo":null,"branch":null,"prNumber":null,"startedAt":"2026-08-12T04:00:00Z","endedAt":null,"host":"mac1","tool":"mcp",
	"transcriptPath":null,"llmModel":null}`

var (
	credentialsRejected4368 = label4271{200, `{"data":null,"errors":[{"message":"bad token","extensions":{"code":"UNAUTHENTICATED"}}]}`}
	requestFailed4368       = label4271{200, `{"data":null,"errors":[{"message":"odd","extensions":{"code":"SOMETHING_ELSE"}}]}`}
)

// The order of the lookups matters (cli#4368): a readable agent before a failure keeps its label; a failure that does
// not repeat before one that does leaves the stop in place; the one warning names the FIRST kind.
func TestSessionListStopRuleKeepsEarlierLabelsAndNamesTheFirstFailure4368(t *testing.T) {
	cases := map[string]struct {
		scout, other label4271
		wantScout    string
		wantWarning  string
	}{
		"success, then a failure that repeats":               {label4271{200, scoutLabel4234}, credentialsRejected4368, "agent:hrn:agent:acme.com:scout", "credentials rejected"},
		"a failure that does not repeat, then one that does": {requestFailed4368, credentialsRejected4368, "agent:agt-scout", "request failed"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var a agentServer4271
			labels := map[string]label4271{"agt-scout": c.scout, "agt-other": c.other, "agt-third": credentialsRejected4368}
			out, errOut, err := a.run(t, page4271(agentOnlyScout4234, agentOnlyOther4234, agentOnlyThird4368), labels, "team", "session", "list")
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(a.lookup, ","); got != "agt-scout,agt-other" {
				t.Errorf("lookups = %s, want agt-scout,agt-other (the third agent is never looked up)", got)
			}
			if f := strings.Fields(rowWith4234(t, out, "s-agent")); len(f) == 0 || f[0] != c.wantScout {
				t.Errorf("the first row's WORKER = %v, want %q", f, c.wantScout)
			}
			for id, raw := range map[string]string{"s-agent3": "agent:agt-other", "s-agent4": "agent:agt-third"} {
				if row := rowWith4234(t, out, id); !strings.Contains(row, raw) {
					t.Errorf("row %s lacks the raw id %q:\n%s", id, raw, row)
				}
			}
			if n := strings.Count(errOut, "warning:"); n != 1 || !strings.Contains(errOut, "("+c.wantWarning+")") {
				t.Errorf("want one warning naming %q, got %q", c.wantWarning, errOut)
			}
		})
	}
}

// The provenance table stops the same way: it shares the labeller with the plain table, and each of its rows reads
// its own session (cli#4368).
func TestSessionProvenanceStopsLookingUpAfterAFailureThatWillRepeat4368(t *testing.T) {
	scoutSession := strings.ReplaceAll(agentOnlyScout4234, "s-agent", "s-p1")
	otherSession := strings.ReplaceAll(agentOnlyOther4234, "s-agent3", "s-p2")
	thirdSession := strings.ReplaceAll(agentOnlyThird4368, "s-agent4", "s-p3")
	items := func(ids ...string) string {
		var parts []string
		for _, id := range ids {
			parts = append(parts, `{"nodeId":"w-`+id+`","sessionId":"`+id+`","workerId":null,"workerName":null,"tool":"github","kind":"pr","ref":"amalitlab/hadron-cli#371","action":"opened","at":"2026-08-13T10:00:00Z","detail":null}`)
		}
		return `{"data":{"teamWorkItems":{"total":` + itoa4234(len(ids)) + `,"items":[` + strings.Join(parts, ",") + `]}}}`
	}
	base := provenanceFor4284("s-p1", scoutSession, "null")
	base["TeamWorkItems"] = items("s-p1", "s-p2", "s-p3")
	a := agentServer4271{sessions: map[string]string{"s-p1": scoutSession, "s-p2": otherSession, "s-p3": thirdSession}}
	labels := map[string]label4271{"agt-scout": credentialsRejected4368, "agt-other": {200, otherLabel4234}, "agt-third": {200, otherLabel4234}}
	args := []string{"team", "session", "list", "--pr", "amalitlab/hadron-cli#371", "-m", "hrn:mem:acme.com:eng-team"}
	out, errOut, err := a.run(t, base, labels, args...)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(a.lookup, ","); got != "agt-scout" {
		t.Errorf("lookups = %s, want only agt-scout: the table stops after rejected credentials", got)
	}
	for id, raw := range map[string]string{"s-p1": "agent:agt-scout", "s-p2": "agent:agt-other", "s-p3": "agent:agt-third"} {
		if row := rowWith4234(t, out, id); !strings.Contains(row, raw) {
			t.Errorf("row %s lacks the raw id %q (the later agents were readable, but not looked up):\n%s", id, raw, row)
		}
	}
	if n := strings.Count(errOut, "warning:"); n != 1 || !strings.Contains(errOut, "(credentials rejected)") {
		t.Errorf("want one warning naming credentials rejected, got %q", errOut)
	}
}
