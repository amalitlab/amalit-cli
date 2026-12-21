//go:build !windows

package cmd

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
)

// amalit-cli#4173 (c), end to end: a second reset while a live helper stands starts no second helper, tells the agent
// how to get out, and `--status` names the checkpoint the cleared context will take (the second one).
func TestSecondResetWithALiveHelperNamesTheSecondCheckpointInStatus4173(t *testing.T) {
	handStarted4142(t)
	url, _ := shedServer(t, nil)
	starts := 0
	t.Cleanup(team.SetClearHelperStarterWithPidForTest(func(string, string) (int, error) { starts++; return 4242, nil }))
	t.Cleanup(team.SetHelperProcessForTest(func(pid int) bool { return pid == 4242 }, func(int) (string, error) { return "T1", nil }))

	run := func(args ...string) (string, string) {
		f, out := testFactory(t)
		var errOut strings.Builder
		f.IOStreams.ErrOut = &errOut
		root := NewRootCmd(f)
		root.SetArgs(append([]string{"team", "session", "reset-context", "--server", url}, args...))
		if err := root.Execute(); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		return out.String(), errOut.String()
	}
	node := func(out string) string {
		var d struct{ Node *string }
		if err := json.Unmarshal([]byte(out), &d); err != nil || d.Node == nil {
			t.Fatalf("receipt: %v\n%s", err, out)
		}
		return *d.Node
	}
	out1, _ := run("--json")
	first := node(out1)
	time.Sleep(1100 * time.Millisecond) // a checkpoint's loc is stamped to the second
	out2, errText := run("--json")
	second := node(out2)
	if first == second {
		t.Fatalf("two resets register two checkpoints: %s", first)
	}
	if starts != 1 {
		t.Fatalf("a live helper stands: %d starts", starts)
	}
	for _, way := range []string{"--status", "/clear"} {
		if !strings.Contains(errText, way) {
			t.Errorf("the refusal names the way out (%s): %q", way, errText)
		}
	}
	statusOut, _ := run("--status", "--json")
	var st struct{ Outcome, Checkpoint string }
	if err := json.Unmarshal([]byte(statusOut), &st); err != nil {
		t.Fatal(err)
	}
	if st.Outcome != "pending" || st.Checkpoint != second {
		t.Fatalf("--status names the checkpoint take-checkpoint will return (%s), got %+v", second, st)
	}
}
