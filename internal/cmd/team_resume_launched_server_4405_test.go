package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// cli#4405 (cor:agt:020:03, #3785): a worker moved to a host with no sign-in to
// the default server resumes with the command its first prompt gives, because
// the server comes from AMALIT_LAUNCHED_SERVER when nothing explicit names one.

// The config package cannot import the poller, so the variable name is pinned
// equal here, where both are visible.
func TestLaunchedServerEnvNameIsThePollers4405(t *testing.T) {
	if config.EnvLaunchedServer != hostpoller.LaunchedServerEnvVar {
		t.Fatalf("config.EnvLaunchedServer = %q, hostpoller.LaunchedServerEnvVar = %q", config.EnvLaunchedServer, hostpoller.LaunchedServerEnvVar)
	}
}

// Launched pair set, no --server and nothing saved: the bare start goes to the
// launched server and resumes the worker's own session, sending the launched
// worker (#3785's rule holds: it is sent against the server it names).
func TestBareStartResumesOnTheLaunchedServer4405(t *testing.T) {
	teamGitDir(t)
	t.Setenv("AMALIT_LAUNCH_GRANT", "")
	gql, captured := captureGraphQL(t, resumeStubs("RESUMED"))
	t.Setenv(launchedWorkerEnv3785, "wkr1")
	t.Setenv(launchedServerEnv3785, gql.URL)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start"})
	if err := root.Execute(); err != nil {
		t.Fatalf("a launched worker's bare start must resume on the launched server: %v", err)
	}
	if got := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; got != "wkr1" {
		t.Fatalf("expectedWorkerRef = %v, want the launched worker", got)
	}
}

// --server naming another server wins over the launched one, and then the
// launched worker is NOT sent (it counts only against the server it names).
func TestServerFlagBeatsTheLaunchedServerOnResume4405(t *testing.T) {
	teamGitDir(t)
	t.Setenv("AMALIT_LAUNCH_GRANT", "")
	gql, captured := captureGraphQL(t, resumeStubs("CHOOSE"))
	t.Setenv(launchedWorkerEnv3785, "wkr1")
	t.Setenv(launchedServerEnv3785, "http://127.0.0.1:1")
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start", "--server", gql.URL})
	err := root.Execute()
	if code := exitCodeFor(err); code != exitcode.Usage {
		t.Fatalf("exit = %d, want the CHOOSE listing's 2 (the flag's server was used)", code)
	}
	if _, sent := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; sent {
		t.Error("the launched worker was sent to a server it does not name")
	}
}

// Launched server named, no sign-in there: refuse naming it, send nothing, and
// attribute nothing to the person: no fallback to the default server or to the
// person's own sign-in (cor:agt:020:03).
func TestLaunchedServerWithNoSignInRefusesAndSendsNothing4405(t *testing.T) {
	teamGitDir(t)
	t.Setenv("AMALIT_LAUNCH_GRANT", "")
	gql, captured := captureGraphQL(t, resumeStubs("RESUMED"))
	t.Setenv(launchedWorkerEnv3785, "wkr1")
	t.Setenv(launchedServerEnv3785, gql.URL)
	f, _ := testFactory(t)
	t.Setenv("AMALIT_TOKEN", "")
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start"})
	err := root.Execute()
	if code := exitCodeFor(err); code != exitcode.AuthRequired {
		t.Fatalf("exit = %d (%v), want the not-signed-in exit %d", code, err, exitcode.AuthRequired)
	}
	if err == nil {
		t.Fatal("no refusal")
	}
	if !strings.Contains(err.Error(), "not signed in to "+gql.URL) {
		t.Errorf("refusal does not name the launched server: %v", err)
	}
	if strings.Contains(err.Error(), config.DefaultServer) {
		t.Errorf("refusal names the default server: %v", err)
	}
	if _, called := captured["ResumeTeamSession"]; called {
		t.Error("a resume was sent with no sign-in")
	}
}

// A person's own shell (neither variable) and a saved server: unchanged, the
// command goes where it was told and sends no expected worker.
func TestPersonsShellStartIsUnchangedByTheLaunchedServerWork4405(t *testing.T) {
	teamGitDir(t)
	captured, err := runBareStart3785(t, resumeStubs("CHOOSE"), launch3785{"", noServer3785}, "")
	if code := exitCodeFor(err); code != exitcode.Usage {
		t.Fatalf("exit = %d, want 2", code)
	}
	if _, sent := resumeInput(t, captured["ResumeTeamSession"])["expectedWorkerRef"]; sent {
		t.Error("an expected worker was sent without a launch signal")
	}
}
