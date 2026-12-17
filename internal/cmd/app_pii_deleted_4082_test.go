package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmd/team"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#4082: `hadron app pii deleted` over deletedAppsWithPiiAccessRecord. Fake
// server only: these pins prove what the CLI sends and how it handles the answer.

const piiDeletedOp4082 = "DeletedAppsWithPiiAccessRecord"

func piiDeleted4082(page string) map[string]string {
	return map[string]string{piiDeletedOp4082: `{"data":{"deletedAppsWithPiiAccessRecord":` + page + `}}`}
}

const (
	piiDeletedPage4082  = `{"hasMore":true,"endCursor":"cur1","items":[{"appId":"app9","name":"Support","deletedAt":"2026-12-10T09:00:00Z"}]}`
	piiDeletedEmpty4082 = `{"hasMore":false,"endCursor":null,"items":[]}`
)

// runPiiDeleted4082 runs unbound (a person at their own terminal) and returns
// both streams.
func runPiiDeleted4082(t *testing.T, responses map[string]string, extra ...string) (*[]attnCall, string, string, error) {
	t.Helper()
	teamGitDir(t)
	srv, calls := attnServer(t, responses)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL, "app", "pii", "deleted"}, extra...))
	err := root.Execute()
	return calls, out.String(), f.IOStreams.ErrOut.(*strings.Builder).String(), err
}

func TestAppPiiDeletedPagingReachesTheWire4082(t *testing.T) {
	calls, _, stderr, err := runPiiDeleted4082(t, piiDeleted4082(piiDeletedPage4082))
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || (*calls)[0].Session != "" || len((*calls)[0].Vars) != 0 {
		t.Fatalf("one call, no session, no variables when the flags are omitted: %+v", *calls)
	}
	if !strings.Contains(stderr, "hadron app pii deleted --after cur1") {
		t.Fatalf("stderr must name the next page: %q", stderr)
	}
	calls, _, stderr, err = runPiiDeleted4082(t, piiDeleted4082(piiDeletedEmpty4082), "--limit", "200", "--after", "cur1")
	if err != nil {
		t.Fatal(err)
	}
	v := (*calls)[0].Vars
	if v["limit"] != float64(200) || v["after"] != "cur1" {
		t.Fatalf("--limit and --after must reach the wire: %+v", v)
	}
	if strings.Contains(stderr, "--after") {
		t.Fatalf("a last page names no next page: %q", stderr)
	}
}

func TestAppPiiDeletedRefusesBadPagingBeforeAnyRequest4082(t *testing.T) {
	for _, argv := range [][]string{{"--limit", "0"}, {"--limit", "201"}, {"--after", " "}, {"app9"}} {
		calls, _, _, err := runPiiDeleted4082(t, piiDeleted4082(piiDeletedEmpty4082), argv...)
		if err == nil || len(*calls) != 0 {
			t.Errorf("%q: want a refusal and no request, got %v %+v", argv, err, *calls)
		}
		if argv[0] != "app9" && exitCodeFor(err) != exitcode.Usage {
			t.Errorf("%q: exit %d, want usage: %v", argv, exitCodeFor(err), err)
		}
	}
}

func TestAppPiiDeletedJSONShape4082(t *testing.T) {
	for _, tc := range []struct{ page, want string }{
		{piiDeletedPage4082, `{"items":[{"appId":"app9","name":"Support","deletedAt":"2026-12-10T09:00:00Z"}],"hasMore":true,"endCursor":"cur1"}`},
		{piiDeletedEmpty4082, `{"items":[],"hasMore":false,"endCursor":null}`},
	} {
		_, out, _, err := runPiiDeleted4082(t, piiDeleted4082(tc.page), "--json")
		if err != nil {
			t.Fatal(err)
		}
		var got, want any
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v: %q", err, out)
		}
		if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
			t.Fatal(err)
		}
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		if string(g) != string(w) {
			t.Errorf("--json = %s, want %s", g, w)
		}
	}
}

func TestAppPiiDeletedText4082(t *testing.T) {
	_, out, _, err := runPiiDeleted4082(t, piiDeleted4082(piiDeletedEmpty4082))
	if err != nil || strings.TrimSpace(out) != "no deleted App whose record you may read" {
		t.Fatalf("empty page: %q %v", out, err)
	}
	_, out, _, err = runPiiDeleted4082(t, piiDeleted4082(piiDeletedPage4082))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"APP ID", "app9", "2026-12-10T09:00:00Z", "Support"} {
		if !strings.Contains(out, want) {
			t.Errorf("table must hold %q: %s", want, out)
		}
	}
}

// The session rule: from a bound worktree the worker session is sent, the
// server refuses, no App is shown and the refusal says why. One request.
func TestAppPiiDeletedBoundWorktreeIsRefused4082(t *testing.T) {
	r := map[string]string{piiDeletedOp4082: refusal3623("APP_NOT_FOUND", "App not found.")}
	calls, out, err := runTeamTask(t, r, "app", "pii", "deleted")
	if err == nil {
		t.Fatalf("a worker's refusal must be an error; stdout %q", out)
	}
	if exitCodeFor(err) != exitcode.NotFound {
		t.Fatalf("exit %d, want %d: %v", exitCodeFor(err), exitcode.NotFound, err)
	}
	if out != "" {
		t.Fatalf("no App is shown: %q", out)
	}
	for _, want := range []string{"a person acting as themselves", "outside the worker's worktree"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal must say %q: %v", want, err)
		}
	}
	if len(*calls) != 1 || (*calls)[0].Session != "s-new" {
		t.Fatalf("one request, under the session, no fallback: %+v", *calls)
	}
}

// Unbound, APP_NOT_FOUND (an App key, a run, an impersonation) says whose list
// it is, without blaming a worker session.
func TestAppPiiDeletedUnboundRefusalHasNoWorkerLine4082(t *testing.T) {
	_, _, _, err := runPiiDeleted4082(t, map[string]string{piiDeletedOp4082: refusal3623("APP_NOT_FOUND", "App not found.")})
	if err == nil || !strings.Contains(err.Error(), "acting as themselves") || strings.Contains(err.Error(), "worker") {
		t.Fatalf("want the neutral person-only line: %v", err)
	}
}

func TestAppPiiDeletedBadBindingRefusesBeforeAnyRequest4082(t *testing.T) {
	writeTeamBinding(t)
	srv, calls := attnServer(t, piiDeleted4082(piiDeletedPage4082))
	setTeamBindingServer(t, srv.URL)
	p := filepath.Join(os.Getenv(team.GitDirEnv), "hadron-team-session.json")
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "app", "pii", "deleted"})
	err := root.Execute()
	if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
		t.Fatalf("exit %d calls %v: %v", exitCodeFor(err), opsOf2631(calls), err)
	}
}

func TestAppPiiDeletedOlderServer4082(t *testing.T) {
	r := map[string]string{piiDeletedOp4082: `{"errors":[{"message":"Cannot query field \"deletedAppsWithPiiAccessRecord\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`}
	_, out, _, err := runPiiDeleted4082(t, r)
	if err == nil || out != "" || !strings.Contains(err.Error(), "too old to list deleted Apps") {
		t.Fatalf("want a clear refusal: %q %v", out, err)
	}
	if exitCodeFor(err) != exitcode.Error || strings.Contains(err.Error(), "\n") {
		t.Fatalf("exit %d, want 1 and one line: %q", exitCodeFor(err), err.Error())
	}
}

func TestAppPiiHelpOnDeletedApps4082(t *testing.T) {
	f, _ := testFactory(t)
	long := func(path ...string) string {
		cmd, _, err := NewRootCmd(f).Find(path)
		if err != nil || cmd.Name() != path[len(path)-1] {
			t.Fatalf("no command %v: %v", path, err)
		}
		return strings.Join(strings.Fields(cmd.Long), " ")
	}
	group, record, deleted := long("app", "pii"), long("app", "pii", "record"), long("app", "pii", "deleted")
	if strings.Contains(group, "no ref these commands take") || !strings.Contains(group, "pii deleted") {
		t.Errorf("group help: %s", group)
	}
	if strings.Contains(record, "Only the managers and the reviewers the App named read the record.") || !strings.Contains(record, "ADMIN or OWNER") {
		t.Errorf("record help: %s", record)
	}
	for _, want := range []string{"ADMIN or OWNER", "13 months", "uninstalled App is not in it"} {
		if !strings.Contains(deleted, want) {
			t.Errorf("deleted help must say %q: %s", want, deleted)
		}
	}
}

// F4, F5: what a later empty page and a cursorless "more" say.
func TestAppPiiDeletedLaterAndCursorlessPages4082(t *testing.T) {
	_, out, _, err := runPiiDeleted4082(t, piiDeleted4082(piiDeletedEmpty4082), "--after", "cur1")
	if err != nil || strings.TrimSpace(out) != "no more deleted Apps whose record you may read" {
		t.Fatalf("later empty page: %q %v", out, err)
	}
	_, _, stderr, err := runPiiDeleted4082(t, piiDeleted4082(`{"hasMore":true,"endCursor":null,"items":[]}`))
	if err != nil || !strings.Contains(stderr, "no cursor") {
		t.Fatalf("more without a cursor must be said: %q %v", stderr, err)
	}
	_, out, _, err = runPiiDeleted4082(t, piiDeleted4082(`{"hasMore":true,"endCursor":null,"items":[]}`))
	if err != nil || strings.TrimSpace(out) != "no Apps on this page" {
		t.Fatalf("an empty page with more to come is not an empty list: %q %v", out, err)
	}
}

// F7: an App's name cannot drive the terminal or break the table.
func TestAppPiiDeletedNameIsSafeInText4082(t *testing.T) {
	_, out, _, err := runPiiDeleted4082(t, piiDeleted4082(`{"hasMore":false,"endCursor":"c","items":[{"appId":"app9","name":"A\u001b[31m\tB\nC","deletedAt":"2026-12-10T09:00:00Z"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out, "\x1b\t") || strings.Count(out, "\n") != 2 {
		t.Fatalf("unsafe table: %q", out)
	}
}

// F2: the id the list gives goes to `record` unchanged, with no App lookup.
func TestAppPiiRecordReadsADeletedAppByID4082(t *testing.T) {
	calls, err := runUnbound3623(t, piiResponses3979(), "app", "pii", "record", "01a0000000000000000000000000dead", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || (*calls)[0].Op != "PiiAccessRecords" || (*calls)[0].Vars["appRef"] != "01a0000000000000000000000000dead" {
		t.Fatalf("one read, by the id as given: %+v", *calls)
	}
}

// F1: the agent contract no longer says a deleted App cannot be read.
func TestAgenticUsageReadsDeletedApps4082(t *testing.T) {
	b, err := os.ReadFile("agentic/agentic-usage.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "a deleted App has no ref these commands take") {
		t.Error("the stale bullet is back")
	}
}

// A real older server answers 400; the refusal quotes its message, not the raw
// response body.
func TestAppPiiDeletedOlderServer400IsShort4082(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"errors":[{"message":"Cannot query field \"deletedAppsWithPiiAccessRecord\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED","stacktrace":["at x"]}}]}`+"\n")
	}))
	t.Cleanup(srv.Close)
	teamGitDir(t)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "app", "pii", "deleted"})
	err := root.Execute()
	if err == nil || exitCodeFor(err) != exitcode.Error {
		t.Fatalf("want exit 1: %v", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "too old to list deleted Apps") || !strings.Contains(msg, `Cannot query field "deletedAppsWithPiiAccessRecord"`) {
		t.Fatalf("message: %q", msg)
	}
	// The server's own message only: not the generic schema-skew text, which
	// nests a second "server said" and advises upgrading the CLI.
	if !strings.HasSuffix(msg, `(server said: Cannot query field "deletedAppsWithPiiAccessRecord" on type "Query".)`) ||
		strings.Count(msg, "server said") != 1 || strings.Contains(msg, "upgrade the CLI") {
		t.Fatalf("want the server's message alone: %q", msg)
	}
	if strings.Contains(msg, "stacktrace") || strings.Contains(msg, "\n") {
		t.Fatalf("the raw body must not be appended: %q", msg)
	}
}

// The quoted server text cannot drive the terminal or add lines.
func TestAppPiiDeletedOlderServerTextIsCleaned4082(t *testing.T) {
	r := map[string]string{piiDeletedOp4082: `{"errors":[{"message":"Cannot query field \"deletedAppsWithPiiAccessRecord\" on type \"Query\". \u001b[31mred\r\nsecond","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`}
	_, _, _, err := runPiiDeleted4082(t, r)
	if err == nil || !strings.Contains(err.Error(), "too old to list deleted Apps") {
		t.Fatalf("want the too-old refusal: %v", err)
	}
	if strings.ContainsAny(err.Error(), "\x1b\r\n") {
		t.Fatalf("control characters must be removed: %q", err.Error())
	}
}
