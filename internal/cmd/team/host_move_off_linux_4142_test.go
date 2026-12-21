package team

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// hadron-cli#4142: `host move` proves with a process census that no agent runs in a worktree, so a macOS host
// (which has no /proc) refuses it, naming Linux, before it touches anything.
func TestHostMoveRefusesOffLinuxNamingLinux4142(t *testing.T) {
	old := hostMovePlatform
	hostMovePlatform = "darwin"
	t.Cleanup(func() { hostMovePlatform = old })
	io, _, _ := output.Test()
	c := newCmdTeamHostMove(&cmdutil.Factory{IOStreams: io})
	c.SilenceUsage = true
	c.SetArgs([]string{"iris", "--from", "host-1", "--to", "host-2", "--config", "/nonexistent/host.yaml", "--receipt", "{}", "--yes"})
	err := c.Execute()
	if err == nil || exitcode.FromError(err) != exitcode.Usage || !strings.Contains(err.Error(), "needs Linux") {
		t.Fatalf("host move off Linux is a usage refusal naming Linux; got %v", err)
	}
}
