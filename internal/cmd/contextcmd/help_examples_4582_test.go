package contextcmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
)

// cli#4582: srv.hadronmemory.com no longer serves anything (the default is https://api-us.amalit.ai), so no `context`
// help may offer it as an example server. The old host stays named on purpose only in the migration path
// (cmdutil's legacy default and docs/how-to/move-from-hadron-to-amalit.md), which this test does not touch.
const deadHost4582 = "srv.hadronmemory.com"

func walkContextHelp4582(c *cobra.Command, visit func(*cobra.Command)) {
	visit(c)
	for _, sub := range c.Commands() {
		walkContextHelp4582(sub, visit)
	}
}

func TestContextHelpNamesNoDeadServer4582(t *testing.T) {
	root := NewCmdContext(&cmdutil.Factory{})
	seen := 0
	walkContextHelp4582(root, func(c *cobra.Command) {
		seen++
		for name, text := range map[string]string{"Short": c.Short, "Long": c.Long, "Example": c.Example} {
			if strings.Contains(text, deadHost4582) {
				t.Errorf("`%s` %s names %s; use %s", c.CommandPath(), name, deadHost4582, config.DefaultServer)
			}
		}
		c.Flags().VisitAll(func(fl *pflag.Flag) {
			if strings.Contains(fl.Usage, deadHost4582) {
				t.Errorf("`%s` flag --%s usage names %s", c.CommandPath(), fl.Name, deadHost4582)
			}
		})
	})
	if seen < 7 {
		t.Fatalf("walked %d commands, want the group and its six subcommands", seen)
	}
}

// The examples that replaced it keep the multi-server picture: `context add` shows two contexts on two different
// servers, one of them the current default, and the group's own example names a second server too.
func TestContextExamplesShowTwoServersAndTheCurrentDefault4582(t *testing.T) {
	root := NewCmdContext(&cmdutil.Factory{}) // the constructors build commands only; they never use the Factory then
	var add *cobra.Command
	for _, c := range root.Commands() {
		if c.Name() == "add" {
			add = c
		}
	}
	if add == nil {
		t.Fatal("no `context add` subcommand found")
	}
	servers := map[string]bool{}
	for _, line := range strings.Split(add.Example, "\n") {
		if _, rest, ok := strings.Cut(line, "--server "); ok {
			if f := strings.Fields(rest); len(f) > 0 {
				servers[f[0]] = true
			}
		}
	}
	if !servers[config.DefaultServer] || len(servers) < 2 {
		t.Errorf("context add examples name servers %v; want %s and a second, different one", servers, config.DefaultServer)
	}
	// The group's own example names some server other than the default.
	other := false
	for _, line := range strings.Split(root.Long, "\n") {
		if _, rest, ok := strings.Cut(line, "--server "); ok {
			if f := strings.Fields(rest); len(f) > 0 && strings.HasPrefix(f[0], "https://") && f[0] != config.DefaultServer {
				other = true
			}
		}
	}
	if !other {
		t.Errorf("the group's example should show a second server, not the default again:\n%s", root.Long)
	}
}
