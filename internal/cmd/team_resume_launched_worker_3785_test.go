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
// agent the host poller launched for a worker carries that worker's id in HADRON_LAUNCHED_WORKER.
// A bare `session start` in a worktree with no binding sends it as expectedWorkerRef, so the server
// binds that worker's own claim or live session instead of listing every session on the account. A
// person's hand start (no such variable) makes the plain call and still lists.

const (
	launchedWorkerEnv3785 = "HADRON_LAUNCHED_WORKER"
	launchedServerEnv3785 = "HADRON_LAUNCHED_SERVER"
)

// runBareStart3785 runs a bare start against a fake server. A test that sets a launched worker gets
// the launched server set to that fake server too (the relaunch's own server), unless it set one.
func runBareStart3785(t *testing.T, stubs map[string]string, extra ...string) (map[string][]byte, error) {
	t.Helper()
	gql, captured := captureGraphQL(t, stubs)
	if os.Getenv(launchedWorkerEnv3785) != "" {
		if _, set := os.LookupEnv(launchedServerEnv3785); !set {
			t.Setenv(launchedServerEnv3785, gql.URL+"/")
		}
	}
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"team", "session", "start", "--server", gql.URL}, extra...))
	err := root.Execute()
	out := map[string][]byte{}
	for k, v := range captured {
		out[k] = v
	}
	return out, err
}

// Done-when 1: launched, no binding, the worker's session open: one start binds it, no list.
func TestLaunchedWorkerWithNoBindingResumesItsOwnSession3785(t *testing.T) {
	dir := teamGitDir(t)
	t.Setenv("HADRON_LAUNCH_GRANT", "")
	t.Setenv(launchedWorkerEnv3785, "wkr1")
	captured, err := runBareStart3785(t, resumeStubs("RESUMED"))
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
	for name, val := range map[string]string{"no variable": "", "blank worker, same server": "   "} {
		t.Run(name, func(t *testing.T) {
			teamGitDir(t)
			t.Setenv("HADRON_LAUNCH_GRANT", "")
			t.Setenv(launchedWorkerEnv3785, val)
			if val == "" {
				t.Setenv(launchedServerEnv3785, "")
			} else {
				t.Setenv(launchedServerEnv3785, "")                        // registers the restore
				if err := os.Unsetenv(launchedServerEnv3785); err != nil { // runBareStart3785 sets it to the fake server
					t.Fatal(err)
				}
			}
			captured, err := runBareStart3785(t, resumeStubs("CHOOSE"))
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
	t.Setenv("HADRON_LAUNCH_GRANT", "")
	t.Setenv(launchedWorkerEnv3785, "wkr1")
	captured, err := runBareStart3785(t, mismatchStubs("LIVE_SESSION"))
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

// A binding for one worker and a launch for another contradict each other: refuse before any
// request rather than resume either.
func TestBindingAndLaunchDisagreeRefusesLocally3785(t *testing.T) {
	dir := teamGitDir(t)
	t.Setenv("HADRON_LAUNCH_GRANT", "")
	t.Setenv(launchedWorkerEnv3785, "wkr9")
	path := writeBinding(t, dir)
	stubs := resumeStubs("RESUMED")
	stubs["GetBoundSessionLiveness"] = `{"data":{"session":{"id":"s-new","startedAt":"2026-08-11T10:00:00Z","endedAt":null,"isLive":false}}}`
	captured, err := runBareStart3785(t, stubs)
	if code := exitCodeFor(err); code != exitcode.Usage {
		t.Fatalf("exit = %d, want 2; err: %v", code, err)
	}
	if _, called := captured["ResumeTeamSession"]; called {
		t.Error("a contradiction must refuse before the resume is sent")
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

// The pair is honoured only against the server the relaunch was made on: every process in the
// agent's tree inherits it, and a QA run against a disposable stack from that shell is not this
// launch. Another server, or no server named, is the plain call, which lists.
func TestLaunchSignalForAnotherServerIsIgnored3785(t *testing.T) {
	for name, server := range map[string]string{"another server": "https://other.invalid", "no server": ""} {
		t.Run(name, func(t *testing.T) {
			teamGitDir(t)
			t.Setenv("HADRON_LAUNCH_GRANT", "")
			t.Setenv(launchedWorkerEnv3785, "wkr1")
			t.Setenv(launchedServerEnv3785, server)
			captured, err := runBareStart3785(t, resumeStubs("CHOOSE"))
			if code := exitCodeFor(err); code != exitcode.Usage {
				t.Fatalf("exit = %d, want the CHOOSE listing's 2", code)
			}
			if _, sent := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; sent {
				t.Error("a launch for another server must not narrow this resume")
			}
		})
	}
}

// The same worker in both is no contradiction: the binding's id is sent, as before.
func TestBindingAndLaunchAgreeResumes3785(t *testing.T) {
	dir := teamGitDir(t)
	t.Setenv("HADRON_LAUNCH_GRANT", "")
	t.Setenv(launchedWorkerEnv3785, "wkr1")
	writeBinding(t, dir)
	stubs := resumeStubs("RESUMED")
	stubs["GetBoundSessionLiveness"] = `{"data":{"session":{"id":"s-new","startedAt":"2026-08-11T10:00:00Z","endedAt":null,"isLive":false}}}`
	captured, err := runBareStart3785(t, stubs)
	if err != nil {
		t.Fatal(err)
	}
	if got := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; got != "wkr1" {
		t.Errorf("expectedWorkerRef = %v", got)
	}
}

// --as and a launch grant are named starts: the launch signal never turns them into a resume.
func TestLaunchSignalNeverChangesANamedStart3785(t *testing.T) {
	teamGitDir(t)
	t.Setenv("HADRON_LAUNCH_GRANT", "")
	t.Setenv(launchedWorkerEnv3785, "wkr9")
	captured, _ := runBareStart3785(t, map[string]string{
		"GetWorker":        `{"data":{"worker":` + irisWorkerJSON + `}}`,
		"TeamSessionsPage": `{"data":{"sessionsPage":{"total":0,"hasMore":false,"items":[]}}}`,
		"StartTeamSession": `{"data":{"startSession":` + startedSessionJSON + `}}`,
	}, "--as", "wkr1")
	if _, called := captured["ResumeTeamSession"]; called {
		t.Error("--as is a named start, never a resume")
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
