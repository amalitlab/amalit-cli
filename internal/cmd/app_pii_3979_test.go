package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#3979: `amalit app pii` (hadron-server#6321's list, reviewers and record).
// Fake server only: these pins prove what the CLI sends and how it handles the
// answer, not the server's guard. The governing rule is the drafted
// pii-access-record spec (no corpus citation): managing the list, naming the
// reviewers and reading the record are a person's own acts, so every command
// but `list` sends the bound worker session and lets the server refuse.

const piiApp3979 = "hrn:app:acme.com:support"

func piiResponses3979() map[string]string {
	return map[string]string{
		"AppPiiAccessList":        `{"data":{"appPiiAccessList":{"revision":3,"entries":[{"kind":"PATH","pattern":"customers/**"},{"kind":"TOOL","pattern":"Read"}]}}}`,
		"SetAppPiiAccessList":     `{"data":{"setAppPiiAccessList":{"appId":"app1","revision":4,"entries":[{"kind":"PATH","pattern":"customers/**"}]}}}`,
		"AppSecurityReviewers":    `{"data":{"appSecurityReviewers":[{"userId":"u1","name":"Kim"}]}}`,
		"SetAppSecurityReviewers": `{"data":{"setAppSecurityReviewers":[{"userId":"u1","name":"Kim"},{"userId":"u2","name":"Sam"}]}}`,
		"PiiAccessRecords": `{"data":{"piiAccessRecords":{"hasMore":true,"endCursor":"cur1","items":[` +
			`{"id":"r1","kind":"ACCESS","recordedAt":"2026-12-15T10:00:00Z","actor":{"id":"w1","kind":"WORKER","name":"Rook","erased":false},"toolName":"Read","harness":"claude","path":"customers/a.csv","sessionId":"s9","listRevision":3,"missedCount":null,"gapFirstAt":null,"gapLastAt":null,"entries":null,"reviewerUserIds":null}]}}}`,
	}
}

func piiEntriesFile3979(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "entries.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// The four commands the session rule governs, each with valid input so the
// server's validation is not what is tested.
type piiSessionCmd3979 struct {
	name string
	op   string
	argv func(t *testing.T) []string
}

func piiSessionCmds3979() []piiSessionCmd3979 {
	return []piiSessionCmd3979{
		{"set", "SetAppPiiAccessList", func(t *testing.T) []string {
			return []string{"app", "pii", "set", piiApp3979, "--file", piiEntriesFile3979(t, `[{"kind":"PATH","pattern":"customers/**"}]`)}
		}},
		{"reviewers list", "AppSecurityReviewers", func(*testing.T) []string { return []string{"app", "pii", "reviewers", "list", piiApp3979} }},
		{"reviewers set", "SetAppSecurityReviewers", func(*testing.T) []string {
			return []string{"app", "pii", "reviewers", "set", piiApp3979, "--user", "u1"}
		}},
		{"record", "PiiAccessRecords", func(*testing.T) []string { return []string{"app", "pii", "record", piiApp3979} }},
	}
}

// Vera's delta 1 (the later "Deltas met" comment): from a bound worktree the
// worker session MUST be sent, so the server refuses a worker; a worker running
// the CLI on its holder's login would otherwise be the holder to the server.
func TestAppPiiSessionRuleSendsTheBoundSession3979(t *testing.T) {
	for _, c := range piiSessionCmds3979() {
		t.Run(c.name, func(t *testing.T) {
			calls, _, err := runTeamTask(t, piiResponses3979(), append(c.argv(t), "--json")...)
			if err != nil {
				t.Fatal(err)
			}
			got := stopCalls(calls, c.op)
			if len(got) != 1 || got[0].Session != "s-new" {
				t.Fatalf("%s from a bound worktree must carry the binding's session s-new: %+v", c.op, got)
			}
		})
	}
}

// A person at their own terminal acts as themselves: nothing is sent.
func TestAppPiiSessionRuleUnboundPersonSendsNoSession3979(t *testing.T) {
	for _, c := range piiSessionCmds3979() {
		t.Run(c.name, func(t *testing.T) {
			calls, err := runUnbound3623(t, piiResponses3979(), append(c.argv(t), "--json")...)
			if err != nil {
				t.Fatalf("an unbound manager must succeed: %v", err)
			}
			got := stopCalls(calls, c.op)
			if len(got) != 1 || got[0].Session != "" {
				t.Fatalf("unbound: one call and no session header: %+v", *calls)
			}
		})
	}
}

// The server's answer for a worker is APP_NOT_FOUND, the same as a missing App,
// so the CLI adds the line that says why. One request, no retry without the
// session, and nothing in the output claims success.
func TestAppPiiWorkerRefusalIsExplainedAndNotRetried3979(t *testing.T) {
	for _, c := range piiSessionCmds3979() {
		t.Run(c.name, func(t *testing.T) {
			r := piiResponses3979()
			r[c.op] = refusal3623("APP_NOT_FOUND", "App not found.")
			calls, out, err := runTeamTask(t, r, c.argv(t)...)
			if err == nil {
				t.Fatalf("a worker's refusal must be an error; stdout %q", out)
			}
			if exitCodeFor(err) != exitcode.NotFound {
				t.Fatalf("exit %d, want %d: %v", exitCodeFor(err), exitcode.NotFound, err)
			}
			msg := strings.ToLower(err.Error())
			if !strings.Contains(msg, "a person's own acts") || !strings.Contains(msg, "outside the worker's worktree") {
				t.Fatalf("the refusal must say these are a person's own acts, run outside the worker's worktree: %v", err)
			}
			if len(*calls) != 1 || (*calls)[0].Op != c.op || (*calls)[0].Session != "s-new" {
				t.Fatalf("exactly one request, under the session, no fallback: %+v", *calls)
			}
		})
	}
}

// Outside a bound worktree an APP_NOT_FOUND really is a wrong App: no extra line.
func TestAppPiiUnboundNotFoundHasNoWorkerLine3979(t *testing.T) {
	r := piiResponses3979()
	r["PiiAccessRecords"] = refusal3623("APP_NOT_FOUND", "App not found.")
	_, err := runUnbound3623(t, r, "app", "pii", "record", piiApp3979)
	if err == nil || strings.Contains(strings.ToLower(err.Error()), "person's own acts") {
		t.Fatalf("an unbound caller gets the plain refusal: %v", err)
	}
}

// A binding that cannot be trusted stops the command before any request.
func TestAppPiiBadBindingRefusesBeforeAnyRequest3979(t *testing.T) {
	for _, c := range piiSessionCmds3979() {
		for _, tc := range []struct {
			name   string
			mutate func(t *testing.T)
		}{
			{"corrupt", func(t *testing.T) {
				p := filepath.Join(os.Getenv(team.GitDirEnv), "hadron-team-session.json")
				if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
					t.Fatal(err)
				}
			}},
			{"incomplete", func(t *testing.T) { rewriteBinding1592(t, func(b map[string]any) { b["sessionId"] = "" }) }},
			{"foreign-server", func(t *testing.T) {
				rewriteBinding1592(t, func(b map[string]any) { b["server"] = "https://other.invalid" })
			}},
		} {
			t.Run(c.name+"/"+tc.name, func(t *testing.T) {
				writeTeamBinding(t)
				srv, calls := attnServer(t, piiResponses3979())
				setTeamBindingServer(t, srv.URL)
				tc.mutate(t)
				f, _ := testFactory(t)
				root := NewRootCmd(f)
				root.SetArgs(append([]string{"--server", srv.URL}, c.argv(t)...))
				err := root.Execute()
				if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
					t.Fatalf("exit %d calls %v: %v", exitCodeFor(err), opsOf2631(calls), err)
				}
			})
		}
	}
}

// `list` is open to a worker session: it works bound and unbound.
func TestAppPiiListWorksBoundAndUnbound3979(t *testing.T) {
	_, out, err := runTeamTask(t, piiResponses3979(), "app", "pii", "list", piiApp3979, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Revision int `json:"revision"`
		Entries  []struct {
			Kind    string `json:"kind"`
			Pattern string `json:"pattern"`
		} `json:"entries"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got.Revision != 3 || len(got.Entries) != 2 || got.Entries[0].Kind != "PATH" || got.Entries[1].Pattern != "Read" {
		t.Fatalf("list --json: %s", out)
	}
	if _, err := runUnbound3623(t, piiResponses3979(), "app", "pii", "list", piiApp3979, "--json"); err != nil {
		t.Fatal(err)
	}
}

func TestAppPiiListEmptyRendersEmptyArray3979(t *testing.T) {
	r := piiResponses3979()
	r["AppPiiAccessList"] = `{"data":{"appPiiAccessList":{"revision":0,"entries":[]}}}`
	_, out, err := runTeamTask(t, r, "app", "pii", "list", piiApp3979, "--json")
	if err != nil || !strings.Contains(out, `"entries": []`) {
		t.Fatalf("an App with no list is revision 0 and entries []: %v %s", err, out)
	}
}

func TestAppPiiListTextShowsRevisionAndEntries3979(t *testing.T) {
	_, out, err := runTeamTask(t, piiResponses3979(), "app", "pii", "list", piiApp3979)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"revision 3", "PATH", "customers/**", "TOOL", "Read"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in: %s", want, out)
		}
	}
}

func TestAppPiiSetSendsEntriesAndPrintsTheReplaceNoticeBeforeWriting3979(t *testing.T) {
	writeTeamBinding(t)
	var errOut *strings.Builder
	var noticeAtWrite string
	srv, calls := attnServerHook(t, piiResponses3979(), func(op string) {
		if op == "SetAppPiiAccessList" && errOut != nil {
			noticeAtWrite = errOut.String()
		}
	})
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	errOut = f.IOStreams.ErrOut.(*strings.Builder)
	root := NewRootCmd(f)
	file := piiEntriesFile3979(t, `[{"kind":"PATH","pattern":"customers/**"},{"kind":"TOOL","pattern":"Read"}]`)
	root.SetArgs([]string{"--server", srv.URL, "app", "pii", "set", piiApp3979, "--file", file, "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	got := stopCalls(calls, "SetAppPiiAccessList")
	if len(got) != 1 {
		t.Fatalf("one write: %+v", *calls)
	}
	entries, _ := got[0].Vars["entries"].([]any)
	if len(entries) != 2 || got[0].Vars["appRef"] != piiApp3979 {
		t.Fatalf("variables: %+v", got[0].Vars)
	}
	first, _ := entries[0].(map[string]any)
	if first["kind"] != "PATH" || first["pattern"] != "customers/**" {
		t.Fatalf("entry: %+v", first)
	}
	for _, want := range []string{"replaces the whole list", "last save wins", "shortened but never emptied"} {
		if !strings.Contains(noticeAtWrite, want) {
			t.Fatalf("the notice must be printed BEFORE the write and say %q; at write time stderr was: %q", want, noticeAtWrite)
		}
	}
	if !strings.Contains(out.String(), `"revision": 4`) {
		t.Fatalf("set --json prints the stored list: %s", out.String())
	}
}

func TestAppPiiSetRefusesBadInputBeforeAnyRequest3979(t *testing.T) {
	for name, body := range map[string]string{
		"not json":      `{nope`,
		"not an array":  `{"kind":"PATH","pattern":"a"}`,
		"unknown kind":  `[{"kind":"FILE","pattern":"a"}]`,
		"lowercase":     `[{"kind":"path","pattern":"a"}]`,
		"missing field": `[{"kind":"PATH"}]`,
		"empty pattern": `[{"kind":"PATH","pattern":""}]`,
		"extra field":   `[{"kind":"PATH","pattern":"a","note":"x"}]`,
		"trailing data": `[{"kind":"PATH","pattern":"a"}] []`,
		"null":          `null`,
		"empty array":   `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			calls, _, err := runTeamTask(t, piiResponses3979(), "app", "pii", "set", piiApp3979, "--file", piiEntriesFile3979(t, body))
			if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
				t.Fatalf("exit %d calls %v: %v", exitCodeFor(err), opsOf2631(calls), err)
			}
		})
	}
	if _, _, err := runTeamTask(t, piiResponses3979(), "app", "pii", "set", piiApp3979); exitCodeFor(err) != exitcode.Usage {
		t.Fatalf("set without --file is a usage error: %v", err)
	}
}

// Each refusal code the gate names is shown in words, with the server's text kept.
func TestAppPiiRefusalCodesAreShownInWords3979(t *testing.T) {
	cases := []struct {
		code, op string
		argv     func(t *testing.T) []string
		want     string
	}{
		{"PII_ACCESS_LIST_EMPTY", "SetAppPiiAccessList", piiSessionCmds3979()[0].argv, "never be emptied"},
		{"PII_ACCESS_LIST_TOO_LARGE", "SetAppPiiAccessList", piiSessionCmds3979()[0].argv, "at most 200 entries"},
		{"PII_ACCESS_PATTERN_INVALID", "SetAppPiiAccessList", piiSessionCmds3979()[0].argv, "pattern"},
		{"SECURITY_REVIEWER_NOT_ELIGIBLE", "SetAppSecurityReviewers", piiSessionCmds3979()[2].argv, "cannot be named a reviewer"},
	}
	for _, c := range cases {
		t.Run(c.code, func(t *testing.T) {
			r := piiResponses3979()
			r[c.op] = refusal3623(c.code, "server text")
			_, _, err := runTeamTask(t, r, c.argv(t)...)
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "server text") {
				t.Fatalf("%s must be explained (%q) and keep the server's text: %v", c.code, c.want, err)
			}
		})
	}
}

func TestAppPiiReviewersSetShapes3979(t *testing.T) {
	calls, _, err := runTeamTask(t, piiResponses3979(), "app", "pii", "reviewers", "set", piiApp3979, "--user", "u1", "--user", "u2", "--json")
	if err != nil {
		t.Fatal(err)
	}
	got := stopCalls(calls, "SetAppSecurityReviewers")
	refs, _ := got[0].Vars["userRefs"].([]any)
	if len(got) != 1 || len(refs) != 2 || refs[0] != "u1" || refs[1] != "u2" {
		t.Fatalf("variables: %+v", got)
	}
	// --none clears: an explicit empty set (the server's replace-the-whole-set write).
	calls, _, err = runTeamTask(t, piiResponses3979(), "app", "pii", "reviewers", "set", piiApp3979, "--none", "--json")
	if err != nil {
		t.Fatal(err)
	}
	got = stopCalls(calls, "SetAppSecurityReviewers")
	refs, ok := got[0].Vars["userRefs"].([]any)
	if len(got) != 1 || !ok || len(refs) != 0 {
		t.Fatalf("--none must send userRefs: [] (not omit it): %s", string(got[0].RawVars))
	}
	for name, argv := range map[string][]string{
		"neither":     {"app", "pii", "reviewers", "set", piiApp3979},
		"both":        {"app", "pii", "reviewers", "set", piiApp3979, "--none", "--user", "u1"},
		"blank user":  {"app", "pii", "reviewers", "set", piiApp3979, "--user", " "},
		"repeat user": {"app", "pii", "reviewers", "set", piiApp3979, "--user", "u1", "--user", "u1"},
	} {
		t.Run(name, func(t *testing.T) {
			calls, _, err := runTeamTask(t, piiResponses3979(), argv...)
			if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
				t.Fatalf("exit %d calls %v: %v", exitCodeFor(err), opsOf2631(calls), err)
			}
		})
	}
}

func TestAppPiiReviewersSetSaysItReplacesTheWholeSet3979(t *testing.T) {
	r := runTeamTaskAll1524
	_, _, errOut, err := r(t, piiResponses3979(), "app", "pii", "reviewers", "set", piiApp3979, "--user", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut, "replaces the whole set") || !strings.Contains(errOut, "last save wins") {
		t.Fatalf("stderr: %q", errOut)
	}
}

func TestAppPiiReviewersListJSON3979(t *testing.T) {
	_, out, err := runTeamTask(t, piiResponses3979(), "app", "pii", "reviewers", "list", piiApp3979, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Reviewers []struct {
			UserID string `json:"userId"`
			Name   string `json:"name"`
		} `json:"reviewers"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Reviewers) != 1 || got.Reviewers[0].UserID != "u1" || got.Reviewers[0].Name != "Kim" {
		t.Fatalf("%v: %s", err, out)
	}
	r := piiResponses3979()
	r["AppSecurityReviewers"] = `{"data":{"appSecurityReviewers":[]}}`
	_, out, err = runTeamTask(t, r, "app", "pii", "reviewers", "list", piiApp3979, "--json")
	if err != nil || !strings.Contains(out, `"reviewers": []`) {
		t.Fatalf("no reviewers must be []: %v %s", err, out)
	}
}

func TestAppPiiRecordPagesAndNeverClaimsACompleteAudit3979(t *testing.T) {
	calls, out, errOut, err := runTeamTaskAll1524(t, piiResponses3979(), "app", "pii", "record", piiApp3979, "--limit", "50", "--after", "curX", "--json")
	if err != nil {
		t.Fatal(err)
	}
	got := stopCalls(calls, "PiiAccessRecords")
	if len(got) != 1 || got[0].Vars["limit"] != float64(50) || got[0].Vars["after"] != "curX" {
		t.Fatalf("variables: %+v", got)
	}
	var page struct {
		HasMore   bool    `json:"hasMore"`
		EndCursor *string `json:"endCursor"`
		Items     []struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			Actor struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
			} `json:"actor"`
			Path string `json:"path"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &page); err != nil || !page.HasMore || page.EndCursor == nil || *page.EndCursor != "cur1" || len(page.Items) != 1 || page.Items[0].Actor.Name != "Rook" || page.Items[0].Path != "customers/a.csv" {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(errOut, "not a complete audit") {
		t.Fatalf("a paged read must say it is not a complete audit: %q", errOut)
	}
	// A single page is never called complete either, whatever hasMore says.
	r := piiResponses3979()
	r["PiiAccessRecords"] = `{"data":{"piiAccessRecords":{"hasMore":false,"endCursor":null,"items":[]}}}`
	calls, out, errOut, err = runTeamTaskAll1524(t, r, "app", "pii", "record", piiApp3979, "--json")
	if err != nil || !strings.Contains(out, `"items": []`) || !strings.Contains(out, `"endCursor": null`) {
		t.Fatalf("empty page: %v %s", err, out)
	}
	if v := stopCalls(calls, "PiiAccessRecords")[0].Vars; v["limit"] != nil || v["after"] != nil {
		t.Fatalf("an omitted --limit/--after must be omitted from the request, not sent as null: %s", string(stopCalls(calls, "PiiAccessRecords")[0].RawVars))
	}
	if strings.Contains(errOut, "complete audit") && !strings.Contains(errOut, "not a complete audit") {
		t.Fatalf("never claims a complete audit: %q", errOut)
	}
}

func TestAppPiiRecordTextShowsTheRow3979(t *testing.T) {
	_, out, errOut, err := runTeamTaskAll1524(t, piiResponses3979(), "app", "pii", "record", piiApp3979)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ACCESS", "Rook", "WORKER", "Read", "customers/a.csv", "2026-12-15T10:00:00Z"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in: %s", want, out)
		}
	}
	if !strings.Contains(errOut, "--after cur1") {
		t.Fatalf("the next-page cursor must be named on stderr: %q", errOut)
	}
}

func TestAppPiiRecordRefusesBadLimitBeforeRequest3979(t *testing.T) {
	for _, lim := range []string{"0", "-1", "201"} {
		calls, _, err := runTeamTask(t, piiResponses3979(), "app", "pii", "record", piiApp3979, "--limit", lim)
		if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
			t.Fatalf("--limit %s: exit %d calls %v: %v", lim, exitCodeFor(err), opsOf2631(calls), err)
		}
	}
}

// Every command refuses a missing or malformed App ref before any request.
func TestAppPiiNeedsAnAppRef3979(t *testing.T) {
	for _, argv := range [][]string{{"app", "pii", "list"}, {"app", "pii", "record"}, {"app", "pii", "reviewers", "list"}, {"app", "pii", "list", "   "}} {
		calls, _, err := runTeamTask(t, piiResponses3979(), argv...)
		if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
			t.Fatalf("%v: exit %d calls %v: %v", argv, exitCodeFor(err), opsOf2631(calls), err)
		}
	}
}

// The parent help must not promise more than the hook delivers (Julius F1, P2):
// the record is what the hooks observed and could post, never a complete audit.
func TestAppPiiHelpDoesNotPromiseACompleteRecord3979(t *testing.T) {
	f, _ := testFactory(t)
	cmd, _, err := NewRootCmd(f).Find([]string{"app", "pii"})
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Join(strings.Fields(cmd.Long), " ") // the help wraps its lines
	for _, want := range []string{"observes", "not a complete audit", "no hook is not covered", "shell command that reads a listed file is not recorded", "retried only by a later hook call", "some misses may not be represented at all"} {
		if !strings.Contains(long, want) {
			t.Errorf("app pii help must say %q: %s", want, cmd.Long)
		}
	}
	if strings.Contains(long, "retried for a bounded time") {
		t.Error("the help must not promise a bounded retry or that every miss shows as a gap row")
	}
	if strings.Contains(long, "reads a listed path or runs a listed tool, one row goes") {
		t.Error("the old categorical promise is back")
	}
}

// An empty --file array is refused in words, since the wire input would omit it.
func TestAppPiiSetEmptyArrayIsRefusedInWords3979(t *testing.T) {
	calls, _, err := runTeamTask(t, piiResponses3979(), "app", "pii", "set", piiApp3979, "--file", piiEntriesFile3979(t, `[]`))
	if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 || err == nil || !strings.Contains(err.Error(), "never be emptied") {
		t.Fatalf("exit %d calls %v: %v", exitCodeFor(err), opsOf2631(calls), err)
	}
}

// list is open to a worker session: it sends none from a bound worktree (blind F5).
func TestAppPiiListSendsNoSessionWhenBound3979(t *testing.T) {
	calls, _, err := runTeamTask(t, piiResponses3979(), "app", "pii", "list", piiApp3979, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if got := stopCalls(calls, "AppPiiAccessList"); len(got) != 1 || got[0].Session != "" {
		t.Fatalf("list must carry no session: %+v", got)
	}
}

func TestAppPiiReviewersSetNoneSaysItReplacesTheWholeSet3979(t *testing.T) {
	_, _, errOut, err := runTeamTaskAll1524(t, piiResponses3979(), "app", "pii", "reviewers", "set", piiApp3979, "--none")
	if err != nil || !strings.Contains(errOut, "replaces the whole set") {
		t.Fatalf("%v: %q", err, errOut)
	}
}

// The next-page hint is pasteable: a cursor or ref with shell metacharacters is quoted (blind F3).
func TestAppPiiRecordNextPageHintIsShellSafe3979(t *testing.T) {
	r := piiResponses3979()
	r["PiiAccessRecords"] = `{"data":{"piiAccessRecords":{"hasMore":true,"endCursor":"a b;$(x)","items":[]}}}`
	_, _, errOut, err := runTeamTaskAll1524(t, r, "app", "pii", "record", piiApp3979)
	if err != nil || !strings.Contains(errOut, "--after 'a b;$(x)'") {
		t.Fatalf("%v: %q", err, errOut)
	}
}

// bindOnWrite3979 binds the worktree the moment the command prints its
// replace-the-whole-list notice, which is after the session was resolved (unbound)
// and before the guard that runs right before the request: a binding that appears
// in between stops the write instead of the person's write leaving a worker's
// worktree (Bianca F2; the cli#3623 pins cover the same guard for Agents).
type bindOnWrite3979 struct {
	t      *testing.T
	dir    string
	server string
	done   bool
}

func (w *bindOnWrite3979) Write(p []byte) (int, error) {
	if !w.done {
		w.done = true
		writeTeamBindingIn(w.t, w.dir, w.server)
	}
	return len(p), nil
}

func TestAppPiiSetRefusesABindingThatAppearedBeforeTheWrite3979(t *testing.T) {
	dir := teamGitDir(t)
	srv, calls := attnServer(t, piiResponses3979())
	f, _ := testFactory(t)
	f.IOStreams.ErrOut = &bindOnWrite3979{t: t, dir: dir, server: srv.URL}
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "app", "pii", "set", piiApp3979, "--file", piiEntriesFile3979(t, `[{"kind":"PATH","pattern":"a/**"}]`)})
	err := root.Execute()
	if exitCodeFor(err) != exitcode.Usage || len(stopCalls(calls, "SetAppPiiAccessList")) != 0 {
		t.Fatalf("exit %d calls %v: %v", exitCodeFor(err), opsOf2631(calls), err)
	}
	if err == nil || !strings.Contains(err.Error(), "no write was sent") || !strings.Contains(strings.ToLower(err.Error()), "outside a bound worktree") {
		t.Fatalf("the refusal must say no write was sent and give the person remedy: %v", err)
	}
}

// cli#4081: a null actor name is not an erased account.
func TestAppPiiRecordNullNameIsNotErasedUnlessErased4081(t *testing.T) {
	row := func(actor string) map[string]string {
		r := piiResponses3979()
		r["PiiAccessRecords"] = `{"data":{"piiAccessRecords":{"hasMore":false,"endCursor":null,"items":[{"id":"r1","kind":"ACCESS","recordedAt":"2026-12-15T10:00:00Z","actor":` + actor + `,"toolName":"Read","harness":"claude","path":"a.csv","sessionId":"s9","listRevision":3,"missedCount":null,"gapFirstAt":null,"gapLastAt":null,"entries":null,"reviewerUserIds":null}]}}}`
		return r
	}
	_, out, _, err := runTeamTaskAll1524(t, row(`{"id":"u77","kind":"PERSON","name":null,"erased":false}`), "app", "pii", "record", piiApp3979)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "(erased)") || !strings.Contains(out, "u77 (PERSON)") {
		t.Fatalf("a null name with erased=false must show the id, not (erased): %s", out)
	}
	_, out, _, err = runTeamTaskAll1524(t, row(`{"id":"u78","kind":"PERSON","name":null,"erased":true}`), "app", "pii", "record", piiApp3979)
	if err != nil || !strings.Contains(out, "(erased) (PERSON)") {
		t.Fatalf("erased=true must still say (erased): %v %s", err, out)
	}
}

// cli#4074: the server made AppSecurityReviewer.name nullable (null when the
// person has no name or the caller may not see it). --json carries the null
// rather than an invented empty string, and the table shows "-".
func TestAppPiiReviewersNullNameIsNullInJSONAndDashInText4074(t *testing.T) {
	r := piiResponses3979()
	r["AppSecurityReviewers"] = `{"data":{"appSecurityReviewers":[{"userId":"u1","name":null},{"userId":"u2","name":"Sam"}]}}`
	_, out, err := runTeamTask(t, r, "app", "pii", "reviewers", "list", piiApp3979, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Reviewers []struct {
			UserID string  `json:"userId"`
			Name   *string `json:"name"`
		} `json:"reviewers"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(got.Reviewers) != 2 || got.Reviewers[0].Name != nil || got.Reviewers[1].Name == nil || *got.Reviewers[1].Name != "Sam" {
		t.Fatalf("null name must stay null and a name must pass through: %s", out)
	}
	if !strings.Contains(out, `"name": null`) {
		t.Fatalf("name must render as JSON null: %s", out)
	}
	_, text, err := runTeamTask(t, r, "app", "pii", "reviewers", "list", piiApp3979)
	if err != nil || !strings.Contains(text, "u1") || !strings.Contains(text, "-") {
		t.Fatalf("text table must show - for a null name: %v %s", err, text)
	}
}

// cli#4342 (cor:api:020): `app pii set` help says a TOOL entry names a tool by either prefix, while the old names are
// accepted, not that it must be an exact name.
func TestPiiSetHelpSaysTheToolPrefixesAreOne4342(t *testing.T) {
	f, _ := testFactory(t)
	c, _, err := NewRootCmd(f).Find([]string{"app", "pii", "set"})
	if err != nil || c == nil {
		t.Fatal(err)
	}
	long := strings.Join(strings.Fields(c.Long), " ")
	if strings.Contains(long, "exact tool name") {
		t.Errorf("a hadron_ and an amalit_ name are one tool, not an exact name: %q", long)
	}
	// cli#4358: each phrase pins one claim, so opposite text cannot pass (cor:api:020: the old names are accepted for a
	// window that ends when every client repo has shipped the rename; the MCP server segment is not normalised today).
	for _, want := range []string{
		"hadron_", "amalit_", "count as one",
		"until the alias window ends",
		"not normalised today",
		"mcp__hadron__",
	} {
		if !strings.Contains(long, want) {
			t.Errorf("help is missing %q: %q", want, long)
		}
	}
}
