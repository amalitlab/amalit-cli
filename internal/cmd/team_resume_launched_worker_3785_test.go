package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// hadron-cli#3785 (cor:agt:020:03, the expected-worker narrowing of hadron-server#3822/#5314): an
// agent the host poller relaunched for a worker carries that worker's id in HADRON_LAUNCHED_WORKER
// and the relaunch's server in HADRON_LAUNCHED_SERVER. A bare `session start` in a worktree with no
// binding, against that same server, sends the worker as expectedWorkerRef, so the server binds
// that worker's own claim or live session instead of listing every session on the account. A
// person's hand start (no such variables) makes the plain call and still lists.

const (
	launchedWorkerEnv3785 = "HADRON_LAUNCHED_WORKER"
	launchedServerEnv3785 = "HADRON_LAUNCHED_SERVER"
)

// launch3785 is the launch environment a test runs under: the launched worker, and the launched
// server as a function of the fake server's URL. Both variables are always set, so a run from a
// relaunched worker's own shell never leaks its pair into the test (Jamir BLIND P2).
type launch3785 struct {
	worker string
	server func(fake string) string
}

func sameServer3785(fake string) string { return fake + "/" }
func noServer3785(string) string        { return "" }

// runBareStart3785 runs a bare start against a fake server; the CLI targets cliPath under it.
func runBareStart3785(t *testing.T, stubs map[string]string, l launch3785, cliPath string, extra ...string) (map[string]json.RawMessage, error) {
	t.Helper()
	t.Setenv("HADRON_LAUNCH_GRANT", "")
	gql, captured := captureGraphQL(t, stubs)
	t.Setenv(launchedWorkerEnv3785, l.worker)
	t.Setenv(launchedServerEnv3785, l.server(gql.URL))
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"team", "session", "start", "--server", gql.URL + cliPath}, extra...))
	return captured, root.Execute()
}

// Done-when 1: launched, no binding, the worker's session open: one start binds it, no list.
func TestLaunchedWorkerWithNoBindingResumesItsOwnSession3785(t *testing.T) {
	dir := teamGitDir(t)
	captured, err := runBareStart3785(t, resumeStubs("RESUMED"), launch3785{"wkr1", sameServer3785}, "")
	if err != nil {
		t.Fatalf("a launched worker's bare start must bind: %v", err)
	}
	if got := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; got != "wkr1" {
		t.Fatalf("expectedWorkerRef = %v, want the launched worker wkr1", got)
	}
	data, rerr := os.ReadFile(filepath.Join(dir, "hadron-team-session.json"))
	var b struct {
		WorkerID string `json:"workerId"`
	}
	if rerr != nil || json.Unmarshal(data, &b) != nil || b.WorkerID != "wkr1" {
		t.Fatalf("binding not written for wkr1: %s %v", data, rerr)
	}
}

// Done-when 2: a person's hand start (no launch signal, no binding) still lists and asks. A blank
// launched worker is no signal either, even against the relaunch's own server.
func TestHandStartWithNoLaunchSignalStillLists3785(t *testing.T) {
	for name, l := range map[string]launch3785{
		"no variables":              {"", noServer3785},
		"blank worker, same server": {"   ", sameServer3785},
	} {
		t.Run(name, func(t *testing.T) {
			teamGitDir(t)
			captured, err := runBareStart3785(t, resumeStubs("CHOOSE"), l, "")
			if code := exitCodeFor(err); code != exitcode.Usage {
				t.Fatalf("exit = %d, want the CHOOSE listing's 2", code)
			}
			if _, sent := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; sent {
				t.Error("no launch signal, so no expected worker may be sent")
			}
		})
	}
}

// Gate: a wrong name binds nothing. The server refuses WORKER_MISMATCH before anything is
// consumed; the refusal says the worker came from the launch, not from a binding that is not there.
func TestLaunchedWorkerMismatchBindsNothing3785(t *testing.T) {
	dir := teamGitDir(t)
	captured, err := runBareStart3785(t, mismatchStubs("LIVE_SESSION"), launch3785{"wkr1", sameServer3785}, "")
	if code := exitCodeFor(err); code != exitcode.Conflict {
		t.Fatalf("exit = %d, want the Conflict RESUME_REFUSED maps to; err: %v", code, err)
	}
	if got := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; got != "wkr1" {
		t.Errorf("expectedWorkerRef = %v", got)
	}
	msg := err.Error()
	if strings.Contains(msg, "last bound") {
		t.Errorf("no binding exists here, so the refusal must not say the worktree was bound: %v", msg)
	}
	for _, want := range []string{"launched", "HADRON_LAUNCHED_WORKER", "Iris", "Greer", "untouched"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal must say %q: %v", want, msg)
		}
	}
	if _, statErr := os.Stat(filepath.Join(dir, "hadron-team-session.json")); !os.IsNotExist(statErr) {
		t.Errorf("a refused resume must write no binding (%v)", statErr)
	}
	if _, called := captured["StartTeamSession"]; called {
		t.Error("a refused resume must not start anything")
	}
}

// The pair is honoured only against the server the relaunch was made on: every process in the
// agent's tree inherits it, and a QA run against a disposable stack from that shell is not this
// launch. Another server, a path that differs only in case (a path is case-sensitive: Jane LOCAL
// F1, Jamir BLIND P2), or no server named, is the plain call, which lists.
func TestLaunchSignalForAnotherServerIsIgnored3785(t *testing.T) {
	for name, tc := range map[string]struct {
		launch  func(string) string
		cliPath string
	}{
		"another server":         {func(string) string { return "https://other.invalid" }, ""},
		"no server":              {noServer3785, ""},
		"path differs in case":   {func(f string) string { return f + "/Prod" }, "/prod"},
		"path differs":           {func(f string) string { return f + "/a" }, "/b"},
		"encoded trailing slash": {func(f string) string { return f + "/prod%2F" }, "/prod"},
		"encoded slash on cli":   {func(f string) string { return f + "/prod" }, "/prod%2F"},
	} {
		t.Run(name, func(t *testing.T) {
			teamGitDir(t)
			captured, err := runBareStart3785(t, resumeStubs("CHOOSE"), launch3785{"wkr1", tc.launch}, tc.cliPath)
			if code := exitCodeFor(err); code != exitcode.Usage {
				t.Fatalf("exit = %d, want the CHOOSE listing's 2", code)
			}
			if _, sent := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; sent {
				t.Error("a launch for another server must not narrow this resume")
			}
		})
	}
}

// The spellings that name the same server do count: scheme and host in any case, a trailing slash.
func TestLaunchSignalForTheSameServerSpelledDifferently3785(t *testing.T) {
	for name, tc := range map[string]struct {
		launch  func(string) string
		cliPath string
	}{
		"trailing slash":    {func(f string) string { return f + "/prod/" }, "/prod"},
		"same path, exact":  {func(f string) string { return f + "/Prod" }, "/Prod"},
		"slash on cli side": {func(f string) string { return f + "/prod" }, "/prod/"},
	} {
		t.Run(name, func(t *testing.T) {
			teamGitDir(t)
			captured, err := runBareStart3785(t, resumeStubs("RESUMED"), launch3785{"wkr1", tc.launch}, tc.cliPath)
			if err != nil {
				t.Fatal(err)
			}
			if got := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; got != "wkr1" {
				t.Errorf("expectedWorkerRef = %v, want wkr1", got)
			}
		})
	}
}

// Scheme and host compare case-insensitively. The fake server listens on 127.0.0.1, whose host has
// no letters, so both sides name it as localhost here, the launch upper-cased.
func TestLaunchSignalHostCaseIsTheSameServer3785(t *testing.T) {
	teamGitDir(t)
	t.Setenv("HADRON_LAUNCH_GRANT", "")
	gql, captured := captureGraphQL(t, resumeStubs("RESUMED"))
	local := strings.Replace(gql.URL, "127.0.0.1", "localhost", 1)
	t.Setenv(launchedWorkerEnv3785, "wkr1")
	t.Setenv(launchedServerEnv3785, strings.ToUpper(local))
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start", "--server", local})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; got != "wkr1" {
		t.Errorf("expectedWorkerRef = %v, want wkr1", got)
	}
}

// A binding for one worker and a launch for another contradict each other: refuse before any
// request rather than resume either.
func TestBindingAndLaunchDisagreeRefusesLocally3785(t *testing.T) {
	dir := teamGitDir(t)
	path := writeBinding(t, dir)
	stubs := resumeStubs("RESUMED")
	stubs["GetBoundSessionLiveness"] = `{"data":{"session":{"id":"s-new","startedAt":"2026-08-11T10:00:00Z","endedAt":null,"isLive":false}}}`
	captured, err := runBareStart3785(t, stubs, launch3785{"wkr9", sameServer3785}, "")
	if code := exitCodeFor(err); code != exitcode.Usage {
		t.Fatalf("exit = %d, want 2; err: %v", code, err)
	}
	for op := range captured {
		t.Errorf("a contradiction must refuse before any request; sent %s", op)
	}
	for _, want := range []string{"wkr9", "Iris", "--as"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal must say %q: %v", want, err)
		}
	}
	if data, _ := os.ReadFile(path); string(data) != bindingFixture {
		t.Errorf("binding must stay unchanged: %s", data)
	}
}

// The same worker in both is no contradiction: the binding's id is sent, as before.
func TestBindingAndLaunchAgreeResumes3785(t *testing.T) {
	dir := teamGitDir(t)
	writeBinding(t, dir)
	stubs := resumeStubs("RESUMED")
	stubs["GetBoundSessionLiveness"] = `{"data":{"session":{"id":"s-new","startedAt":"2026-08-11T10:00:00Z","endedAt":null,"isLive":false}}}`
	captured, err := runBareStart3785(t, stubs, launch3785{"wkr1", sameServer3785}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; got != "wkr1" {
		t.Errorf("expectedWorkerRef = %v", got)
	}
}

// --as is a named start: the launch signal never turns it into a resume, and it still starts.
func TestLaunchSignalNeverChangesANamedStart3785(t *testing.T) {
	teamGitDir(t)
	captured, err := runBareStart3785(t, map[string]string{
		"GetWorker":        `{"data":{"worker":` + irisWorkerJSON + `}}`,
		"TeamSessionsPage": `{"data":{"sessionsPage":{"total":0,"hasMore":false,"items":[]}}}`,
		"StartTeamSession": `{"data":{"startSession":` + startedSessionJSON + `}}`,
	}, launch3785{"wkr9", sameServer3785}, "", "--as", "wkr1")
	if err != nil {
		t.Fatalf("a named start must still start: %v", err)
	}
	if _, called := captured["ResumeTeamSession"]; called {
		t.Error("--as is a named start, never a resume")
	}
	if _, called := captured["StartTeamSession"]; !called {
		t.Error("the named start sent no StartTeamSession")
	}
}

func TestSessionStartHelpNamesTheLaunchSignal3785(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start", "--help"})
	root.SetOut(out)
	_ = root.Execute()
	help := strings.Join(strings.Fields(out.String()), " ")
	for _, name := range []string{launchedWorkerEnv3785, launchedServerEnv3785} {
		if !strings.Contains(help, name) {
			t.Errorf("help must name %s", name)
		}
	}
}
