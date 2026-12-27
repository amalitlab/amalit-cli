package cmd

import (
	"strings"
	"testing"
)

// cli#4554 (epic #6382 W10, amalit-server#8884): a rename re-mints a Worker's URN and the old
// text stops resolving. Help that still says the URN never changes sends a person to keep a
// ref that a rename breaks; it must say the id is what survives.
func TestWorkerHelpDoesNotPromiseAStableURN4554(t *testing.T) {
	for _, argv := range [][]string{{"team", "worker", "--help"}, {"team", "worker", "rename", "--help"}} {
		t.Run(strings.Join(argv[1:len(argv)-1], " "), func(t *testing.T) {
			f, out := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(argv)
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			flat := strings.Join(strings.Fields(strings.ToLower(out.String())), " ")
			for _, bad := range []string{"urn never changes", "slug and the urn stay", "published links keep working", "permanent derived slug"} {
				if strings.Contains(flat, bad) {
					t.Errorf("help still promises a stable URN (%q)", bad)
				}
			}
			for _, want := range []string{"rename", "id"} {
				if !strings.Contains(flat, want) {
					t.Errorf("help must mention %q", want)
				}
			}
			if !strings.Contains(flat, "a rename changes the urn") && !strings.Contains(flat, "re-mints") && !strings.Contains(flat, "changes its urn") {
				t.Errorf("help must say a rename changes the URN:\n%s", flat)
			}
		})
	}
}
