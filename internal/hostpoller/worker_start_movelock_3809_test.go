package hostpoller

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/delivery"
)

// moveTarget makes the start's worktree a real tree with a .git directory, so
// its host-move lock is a real kernel lock.
func moveTarget(t *testing.T, p *Poller) string {
	t.Helper()
	dir := p.startCfg.WorktreePath("repo/iris")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A manager's worker.start into a tree a `team host move` is launching into is
// reported failed, naming the move, and launches nothing (hadron-cli#3809
// acceptance 1, 4). It keeps no state: once the move releases the lock, a
// start behaves as today, though the lock file stays (acceptance 2).
func TestWorkerStartRefusesAHeldMoveLock3809(t *testing.T) {
	p, srv, host := testPoller(t)
	dir := moveTarget(t, p)
	release, err := delivery.LockMove(dir)
	if err != nil {
		t.Fatal(err)
	}
	srv.notDone["s1"] = 1
	srv.batches = [][]Operation{{startOp()}}
	step(t, p)
	r := only(t, srv)
	if r.outcome != Failed || !strings.Contains(r.reason, "`team host move` is launching in repo/iris") || !strings.Contains(r.reason, "nothing was launched") {
		t.Errorf("a held move lock must fail the start, naming the move: %+v", r)
	}
	if len(host.launches) != 0 {
		t.Fatalf("a held move lock must launch nothing, launched %d", len(host.launches))
	}

	release()
	if _, err := os.Lstat(filepath.Join(dir, ".git", "hadron-host-move.lock")); err != nil {
		t.Fatalf("the released lock leaves its file; this test needs it: %v", err)
	}
	again := startOp()
	again.ID = "s2"
	srv.notDone["s2"] = 1
	srv.batches = [][]Operation{{again}}
	step(t, p)
	var second *report
	for _, rep := range srv.finalReports() {
		if rep.id == "s2" {
			second = &rep
		}
	}
	if second == nil || second.outcome != Succeeded {
		t.Fatalf("after the move releases its lock a start succeeds as today: %+v", second)
	}
	if len(host.launches) != 1 {
		t.Fatalf("the start after release launches once, launched %d", len(host.launches))
	}
}

// A lock file nobody holds refuses nothing (acceptance 2).
func TestWorkerStartIgnoresALeftoverMoveLockFile3809(t *testing.T) {
	p, srv, host := testPoller(t)
	dir := moveTarget(t, p)
	if err := os.WriteFile(filepath.Join(dir, ".git", "hadron-host-move.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	srv.notDone["s1"] = 1
	srv.batches = [][]Operation{{startOp()}}
	step(t, p)
	if r := only(t, srv); r.outcome != Succeeded {
		t.Fatalf("a leftover lock file must not refuse the start: %+v", r)
	}
	if len(host.launches) != 1 {
		t.Fatalf("launched %d", len(host.launches))
	}
}

// A lock the poller cannot read fails closed, like the occupancy scan.
func TestWorkerStartFailsClosedOnAnUnreadableMoveLock3809(t *testing.T) {
	p, srv, host := testPoller(t)
	p.moveLockHeld = func(string) (bool, error) { return false, errors.New("permission denied") }
	srv.notDone["s1"] = 1
	srv.batches = [][]Operation{{startOp()}}
	step(t, p)
	r := only(t, srv)
	if r.outcome != Failed || !strings.Contains(r.reason, "could not tell whether a `team host move` is launching") || !strings.Contains(r.reason, "permission denied") {
		t.Errorf("an unreadable move lock must fail closed: %+v", r)
	}
	if len(host.launches) != 0 {
		t.Fatalf("launched %d", len(host.launches))
	}
}

// The move is named even when the tree is occupied (the move's own agent may
// already run there) or the scan cannot tell (PR #3824 BLIND F1): the lock is
// read before those guards.
func TestWorkerStartNamesTheMoveBeforeTheOccupancyScan3809(t *testing.T) {
	for name, set := range map[string]func(*fakeHost){
		"occupied":   func(h *fakeHost) { h.occupant = "pid 4242, claude" },
		"scan fails": func(h *fakeHost) { h.occupantErr = errors.New("cannot read /proc") },
	} {
		t.Run(name, func(t *testing.T) {
			p, srv, host := testPoller(t)
			set(host)
			release, err := delivery.LockMove(moveTarget(t, p))
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			srv.notDone["s1"] = 1
			srv.batches = [][]Operation{{startOp()}}
			step(t, p)
			r := only(t, srv)
			if r.outcome != Failed || !strings.Contains(r.reason, "`team host move` is launching in repo/iris") {
				t.Errorf("a held move lock is named before the scan: %+v", r)
			}
			if len(host.launches) != 0 {
				t.Fatalf("launched %d", len(host.launches))
			}
		})
	}
}
