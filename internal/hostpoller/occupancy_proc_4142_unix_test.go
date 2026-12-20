//go:build !windows

package hostpoller

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hadron-cli#4142: the occupancy check that guards worktree.remove fails closed where there is no process table.

func TestOccupancyFailsClosedWhereThereIsNoProcessTable4142(t *testing.T) {
	tree := t.TempDir()
	old := occupancyProcDir
	occupancyProcDir = filepath.Join(t.TempDir(), "no-such-proc") // a machine with no /proc (macOS)
	t.Cleanup(func() { occupancyProcDir = old })
	for name, scan := range map[string]func(string) (string, error){
		"occupied":         occupied,
		"occupiedForStart": occupiedForStart,
	} {
		who, err := scan(tree)
		if err == nil {
			t.Errorf("%s: with no process table the answer is %q and no error, which reads as an empty tree: a worktree.remove would go ahead", name, who)
			continue
		}
		if !strings.Contains(err.Error(), "/proc") {
			t.Errorf("%s: the error names what is missing: %v", name, err)
		}
	}
	// The same answer through the host the poller asks.
	if _, err := (ExecHost{}).Occupied(t.Context(), tree); err == nil {
		t.Error("ExecHost.Occupied must fail closed without a process table")
	}
}

func TestOccupancyAnswersWhereThereIsAProcessTable4142(t *testing.T) {
	if _, err := os.ReadDir("/proc"); err != nil {
		t.Skip("needs Linux /proc")
	}
	// Linux is unchanged: an empty tree on a machine with /proc is empty, and that is an answer, not an error.
	if who, err := occupied(t.TempDir()); err != nil || who != "" {
		t.Fatalf("an empty tree on a machine with /proc: %q, %v", who, err)
	}
}
