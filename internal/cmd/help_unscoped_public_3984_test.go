package cmd

import (
	"strings"
	"testing"
)

// cli#3984: a read that names no memory leaves out public memories the caller
// has no tie to (hadron-server#470, cor:api:100:01 "Omitted, in a search").
func TestHelpUnscopedPublicLeftOut3984(t *testing.T) {
	for _, c := range []struct {
		name string
		path []string
		want []string
	}{
		{"search", []string{"search"}, []string{
			"every memory you can read, except public memories you have no tie to; naming such a memory with -m still searches it",
		}},
		{"node list", []string{"node", "list"}, []string{
			"without it the list covers every memory you can read, except public memories you have no tie to; naming such a memory with -m still lists it",
		}},
		{"spec find long and flag", []string{"spec", "find"}, []string{
			"when none is chosen, every memory you can read, except public memories you have no tie to; naming such a memory with -m still searches it",
			"else every memory you can read but unrelated public ones)",
		}},
		{"spec list flag", []string{"spec", "list"}, []string{
			"else every memory you can read but unrelated public ones)",
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			help := flatHelp1053S2(t, c.path...)
			for _, w := range c.want {
				if !strings.Contains(help, w) {
					t.Errorf("help %v lacks %q", c.path, w)
				}
			}
		})
	}
}
