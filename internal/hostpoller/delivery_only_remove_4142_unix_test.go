//go:build !windows

package hostpoller

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// procHost is the fake host with the REAL occupancy scan, so a missing process table reaches worktree.remove the
// way it does on a Mac (ExecHost.Occupied is what the platform path wires).
type procHost struct{ *fakeHost }

func (procHost) Occupied(ctx context.Context, path string) (string, error) {
	return ExecHost{}.Occupied(ctx, path)
}

func TestWorktreeRemoveFailsClosedWithoutAProcessTableAndLeaksNoPath4142(t *testing.T) {
	p, srv, host := testPoller(t)
	tree := p.startCfg.WorktreePath("repo/iris")
	if err := os.MkdirAll(tree, 0o700); err != nil { // the scan resolves the tree first, so it must exist
		t.Fatal(err)
	}
	p.host = procHost{host}
	old := occupancyProcDir
	occupancyProcDir = filepath.Join(t.TempDir(), "no-such-proc")
	t.Cleanup(func() { occupancyProcDir = old })
	srv.batches = [][]Operation{{removeOp()}}
	step(t, p)
	r := only(t, srv)
	if r.outcome != Failed || !strings.Contains(r.reason, "could not tell whether a process is working in it") {
		t.Fatalf("a worktree.remove with no process table is FAILED, not carried out: %+v", r)
	}
	if len(host.removed) != 0 {
		t.Errorf("nothing may be removed: %v", host.removed)
	}
	if strings.Contains(r.reason, tree) || strings.Contains(r.reason, filepath.Dir(tree)) {
		t.Errorf("the reason goes to the server and carries no local path: %q", r.reason)
	}
}

func TestOccupancyReadsTheRealProcByDefault4142(t *testing.T) {
	if occupancyProcDir != "/proc" {
		t.Fatalf("the occupancy scan reads %q by default; only a test points it elsewhere", occupancyProcDir)
	}
}
