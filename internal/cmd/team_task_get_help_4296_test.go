package cmd

import (
	"strings"
	"testing"
)

// cli#4296: a reader looking for "show" or "view" on `team task` must be told that
// `team task get <handle>` reads one task with its description (the brief).
func TestTeamTaskHelpNamesGetAsTheWayToReadOneTask4296(t *testing.T) {
	for _, args := range [][]string{{"team", "task", "--help"}, {"team", "task", "get", "--help"}} {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		text := out.String()
		if !strings.Contains(text, "description") || !strings.Contains(text, "no show or view verb") {
			t.Errorf("%v help does not name get as the way to read one task with its description:\n%s", args, text)
		}
		if args[len(args)-2] == "task" && !strings.Contains(text, "team task get <handle>") {
			t.Errorf("%v help does not name `team task get <handle>`", args)
		}
	}
}
