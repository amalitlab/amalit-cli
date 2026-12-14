package hostpoller

import (
	"strings"
	"testing"
)

// hadron-cli#3785 (cor:agt:020:03): a relaunch under a still-open session tells the agent which
// worker it was launched for, and on which server, so a bare `session start` in a worktree with no
// binding can name that worker as the expected one instead of listing every session on the
// account. A relaunch carries no grant, so nothing else names it.

func envValue(env []string, name string) (string, int) {
	val, n := "", 0
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok {
			val, n = v, n+1
		}
	}
	return val, n
}

// worker.start's grant names the worker and is redeemed on the server the agent resolves: the start
// gets neither variable, so the signal never rides beside a grant.
func TestWorkerStartCarriesNoLaunchedWorker3785(t *testing.T) {
	p, srv, _ := testPoller(t)
	orcaWorker(p, t.TempDir()+"/disk", LauncherProfile{Family: "claude", Mode: ModeLong, Account: "a"}, AccountProfile{Bin: "claude-holger"})
	rec := &recordedOrca{}
	p.EnableOrcaLaunch(rec.launch, ConfigProfiles{Cfg: p.startCfg})
	srv.notDone["s1"] = 2
	srv.batches = [][]Operation{{startOp()}}
	step(t, p)
	if len(rec.specs) != 1 {
		t.Fatalf("orca launches = %d", len(rec.specs))
	}
	for _, name := range []string{"HADRON_LAUNCHED_WORKER", "HADRON_LAUNCHED_SERVER"} {
		if _, n := envValue(rec.specs[0].Env, name); n != 0 {
			t.Errorf("a granted start carries %s: %q", name, rec.specs[0].Env)
		}
	}
}

// The poller's own launched worker and server (a poller started from a launched agent's shell) are
// that agent's, never a child's: they do not pass through the scrubbed environment.
func TestPollersOwnLaunchedWorkerIsScrubbed3785(t *testing.T) {
	env := agentEnv([]string{"HADRON_LAUNCHED_WORKER=id-host-agent", "HADRON_LAUNCHED_SERVER=https://h.invalid", "PATH=/bin"}, "")
	for _, name := range []string{"HADRON_LAUNCHED_WORKER", "HADRON_LAUNCHED_SERVER"} {
		if _, n := envValue(env, name); n != 0 {
			t.Errorf("the poller's own %s leaked: %q", name, env)
		}
	}
}
