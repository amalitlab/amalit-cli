package memory

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
)

// Both --max-rev-count strings in `memory set` (the usage block and the flag
// text) must state that the platform cap also limits the number and a node
// keeps the lower of the two, and that "memory get" shows only the memory's
// own number (#3991). "default 10" alone reads as a promise that a larger
// value is kept.
func TestMemorySetMaxRevCountHelpStatesLowerOfTwo(t *testing.T) {
	var set *cobra.Command
	walk(NewCmdMemory(cmdutil.NewFactory()), func(c *cobra.Command) {
		if c.CommandPath() == "memory set" || strings.HasSuffix(c.CommandPath(), " memory set") {
			set = c
		}
	})
	if set == nil {
		t.Fatal("memory set not found")
	}
	flag := set.Flags().Lookup("max-rev-count")
	if flag == nil {
		t.Fatal("--max-rev-count not found")
	}
	for name, text := range map[string]string{"flag usage": flag.Usage, "long help": set.Long} {
		for _, want := range []string{"platform cap", "lower of the two", "memory get shows only", "own number as set", "can differ", "happen to match"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not say %q:\n%s", name, want, text)
			}
		}
	}
}
