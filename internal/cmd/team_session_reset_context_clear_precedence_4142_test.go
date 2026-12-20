//go:build linux

package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

// A host-launched agent in an Orca terminal has the terminal handle set too. Its reset is the ordinary hosted one:
// the pinned pid wins, then a configured exit helper, and only then the clear path (hadron-cli#4142).

func spyStarter4142(t *testing.T) *int {
	t.Helper()
	calls := 0
	t.Cleanup(team.SetClearHelperStarterForTest(func(string, string) error { calls++; return nil }))
	return &calls
}

func TestResetContextAPinnedHostAgentKeepsTheSignalPathDespiteATerminalHandle4142(t *testing.T) {
	bindWorktree(t)
	signals := hostRun(t, &ownTerminal{res: input(tp.InputEmpty, nil)})
	t.Setenv(team.OrcaTerminalHandleEnv, "term_c")
	starts := spyStarter4142(t)
	url, _ := shedServer(t, nil)
	out, err := runResetContext(t, url, "--json")
	if err != nil || !strings.Contains(out, `"exit": "signal-pending"`) || !strings.Contains(out, `"relaunch": "pending"`) {
		t.Fatalf("a provable host pid keeps the signal path: %v\n%s", err, out)
	}
	if *signals != 1 || *starts != 0 {
		t.Fatalf("one signal and no clear helper: signals %d helpers %d", *signals, *starts)
	}
}

func TestResetContextAConfiguredExitHelperBeatsTheClearPath4142(t *testing.T) {
	bindWorktree(t)
	t.Setenv(team.AgentPIDEnv, "")
	t.Setenv(team.OrcaTerminalHandleEnv, "term_c")
	stubOwnInput4142(t, tp.InputEmpty)
	starts := spyStarter4142(t)
	url, _ := shedServer(t, nil)
	rig, out, _, err := runRig3299(t, url, nil, nil)
	if err != nil || !strings.Contains(out, `"exit": "helper-pending"`) || !rig.ran() {
		t.Fatalf("a configured exit helper keeps helper-pending: %v\n%s", err, out)
	}
	if *starts != 0 {
		t.Fatalf("no clear helper beside an exit helper: %d", *starts)
	}
}
