package cmd

import (
	"strings"
	"testing"
)

// cli#4434: a quoted command in `team grant add|rm` help must not be broken across a
// line, or a reader copying 'amalit team grant app-list' gets half of it.
func TestTeamGrantAddRmHelpKeepsQuotedCommandsOnOneLine4434(t *testing.T) {
	for _, verb := range []string{"add", "rm"} {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"team", "grant", verb, "--help"})
		if err := root.Execute(); err != nil {
			t.Fatalf("%s: %v", verb, err)
		}
		if !strings.Contains(out.String(), "'amalit team grant app-list'") {
			t.Errorf("team grant %s --help breaks 'amalit team grant app-list' across a line", verb)
		}
	}
}
