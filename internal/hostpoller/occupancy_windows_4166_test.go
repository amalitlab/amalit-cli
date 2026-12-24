//go:build windows

package hostpoller

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// hadron-cli#4166: the Windows occupancy scan answered "nobody" where it cannot tell, so worktree.remove carried on
// on a host that runs under --config. It now refuses with the same kind of error the unix scan gives where there is
// no process table (#4142). The refusal is for worktree.remove only: occupiedForStart keeps answering none, so
// worker.start keeps working on Windows.

func TestOccupiedOnWindowsCannotTellAndLeaksNoPath4166(t *testing.T) {
	dir := t.TempDir()
	who, err := occupied(dir)
	if err == nil {
		t.Fatalf("occupied(%q) = %q, nil: a scan that cannot tell must say so, not answer nobody", dir, who)
	}
	if who != "" {
		t.Errorf("who = %q, want none alongside the error", who)
	}
	if !strings.Contains(err.Error(), "cannot tell which processes work in the tree") {
		t.Errorf("the reason does not say it cannot tell: %q", err)
	}
	if strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), filepath.Dir(dir)) {
		t.Errorf("the reason goes to the server and carries no local path: %q", err)
	}
}

// The method the host calls (worktree.remove reads its error as a refusal: ops.go, pinned by the tests of that path,
// which cannot build their poller on Windows: the fixture's paths are unix paths).
func TestExecHostOccupiedOnWindowsErrorsSoWorktreeRemoveRefuses4166(t *testing.T) {
	who, err := ExecHost{}.Occupied(context.Background(), t.TempDir())
	if err == nil || who != "" {
		t.Fatalf("ExecHost.Occupied = %q, %v: worktree.remove would read this as nobody working in the tree", who, err)
	}
}

// worker.start is not covered by the approval: it keeps working on Windows.
func TestOccupiedForStartOnWindowsStillAnswersNone4166(t *testing.T) {
	who, err := occupiedForStart(t.TempDir())
	if err != nil || who != "" {
		t.Fatalf("occupiedForStart = %q, %v; worker.start must keep working on Windows", who, err)
	}
}
