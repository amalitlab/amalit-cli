package cmd

import (
	"regexp"
	"strings"
	"testing"
)

// quotedAmalitCmd matches a quoted 'amalit ...' command, across a line break
// too, so a split one is found rather than missed.
var quotedAmalitCmd = regexp.MustCompile(`'amalit [^']*'`)

// cli#4434, cli#4441: every quoted command in `team grant add|rm` help must sit on
// one line (a reader copying it gets all of it) and must name a command that
// exists (the help must not point at one that is not built).
func TestTeamGrantAddRmHelpQuotedCommandsAreWholeAndReal4441(t *testing.T) {
	for _, verb := range []string{"add", "rm"} {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"team", "grant", verb, "--help"})
		if err := root.Execute(); err != nil {
			t.Fatalf("%s: %v", verb, err)
		}
		quoted := quotedAmalitCmd.FindAllString(out.String(), -1)
		if len(quoted) == 0 {
			t.Fatalf("team grant %s --help quotes no 'amalit ...' command; the check would pass vacuously", verb)
		}
		for _, q := range quoted {
			if strings.Contains(q, "\n") {
				t.Errorf("team grant %s --help breaks %q across a line", verb, q)
				continue
			}
			var args []string // the command words, up to a <placeholder> or --flag
			for _, w := range strings.Fields(strings.Trim(q, "'"))[1:] {
				if strings.HasPrefix(w, "<") || strings.HasPrefix(w, "-") {
					break
				}
				args = append(args, w)
			}
			found, _, err := NewRootCmd(f).Find(args)
			if err != nil || found == nil || found.Name() != args[len(args)-1] {
				t.Errorf("team grant %s --help quotes %s, which is not a command", verb, q)
			}
		}
	}
}
