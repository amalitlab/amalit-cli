package contextcmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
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
				t.Errorf("`%s` %s names %s; use https://api-us.amalit.ai", c.CommandPath(), name, deadHost4582)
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

// The examples that replaced it still show a working `context add --server` line.
func TestContextAddExampleShowsTheCurrentDefaultServer4582(t *testing.T) {
	for _, c := range NewCmdContext(&cmdutil.Factory{}).Commands() {
		if c.Name() == "add" && !strings.Contains(c.Example, "--server https://api-us.amalit.ai") {
			t.Errorf("context add examples %q lack --server https://api-us.amalit.ai", c.Example)
		}
	}
}
