//go:build windows

package hostpoller

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hadron-cli#4166: the Windows occupancy scan answered "nobody" where it cannot tell, so worktree.remove carried on
// on a host that runs under --config. It now refuses with the same kind of error the unix scan gives where there is
// no process table (#4142). worker.start is out of scope (QSI B covers worktree.remove only): occupiedForStart keeps
// answering none.

// procHostWin is the fake host with the REAL occupancy scan, as the platform path wires it.
type procHostWin struct{ *fakeHost }

func (procHostWin) Occupied(ctx context.Context, path string) (string, error) {
	return ExecHost{}.Occupied(ctx, path)
}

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

func TestWorktreeRemoveOnWindowsIsFailedNotCarriedOut4166(t *testing.T) {
	p, srv, host := testPoller(t)
	tree := p.startCfg.WorktreePath("repo/iris")
	if err := os.MkdirAll(tree, 0o700); err != nil {
		t.Fatal(err)
	}
	p.host = procHostWin{host}
	srv.batches = [][]Operation{{removeOp()}}
	step(t, p)
	r := only(t, srv)
	if r.outcome != Failed || !strings.Contains(r.reason, "could not tell whether a process is working in it") {
		t.Fatalf("a worktree.remove on Windows is FAILED with the reason, never done: %+v", r)
	}
	if len(host.removed) != 0 {
		t.Errorf("nothing may be removed: %v", host.removed)
	}
}

// worker.start is not covered by the approval: it keeps working on Windows.
func TestOccupiedForStartOnWindowsStillAnswersNone4166(t *testing.T) {
	who, err := occupiedForStart(t.TempDir())
	if err != nil || who != "" {
		t.Fatalf("occupiedForStart = %q, %v; worker.start must keep working on Windows", who, err)
	}
}
