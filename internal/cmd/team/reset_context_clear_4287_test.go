//go:build !windows

package team

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// amalit-cli#4287: the optional P3s of #4275's seats, pinned where an item can be.

// S-F1: inside the lock the clear request and the helper's record are read through the lock's handle, the directory
// that was secured, never by the path (a path can name another directory by then).
func TestReadsUnderTheLockGoThroughTheHandle4287(t *testing.T) {
	secured, named := t.TempDir(), t.TempDir() // the handle's directory, and a different one the path names
	root, err := os.OpenRoot(secured)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	h := cacheHandle{loc: bindingLoc{dir: named}, root: root}

	here := req4173(cpOne, time.Minute)
	there := req4173(cpTwo, time.Minute)
	if err := writeClearRequest(bindingLoc{dir: secured}, here); err != nil {
		t.Fatal(err)
	}
	if err := writeClearRequest(bindingLoc{dir: named}, there); err != nil {
		t.Fatal(err)
	}
	got, ok, err := h.readClearRequest()
	if err != nil || !ok || got.Checkpoint != cpOne {
		t.Fatalf("the request is read from the handle's directory (%s), not the path's: %+v ok=%v err=%v", cpOne, got, ok, err)
	}

	mine := resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpOne, StartedAt: time.Now().UTC(), Outcome: resetCleared}
	other := mine
	other.Checkpoint = cpTwo
	if err := writeResetStatus(bindingLoc{dir: secured}, mine); err != nil {
		t.Fatal(err)
	}
	if err := writeResetStatus(bindingLoc{dir: named}, other); err != nil {
		t.Fatal(err)
	}
	rec, err := h.readHelperRecord()
	if err != nil || rec.Checkpoint != cpOne {
		t.Fatalf("the record is read from the handle's directory: %+v err=%v", rec, err)
	}

	// With no handle root (a worktree's git dir) the path is used as it always was.
	plain := cacheHandle{loc: bindingLoc{dir: named}}
	if got, ok, err := plain.readClearRequest(); err != nil || !ok || got.Checkpoint != cpTwo {
		t.Fatalf("no root: the path is read: %+v ok=%v err=%v", got, ok, err)
	}
}

// L-F1: pidAlive reads the process state and decides through procStateIsDead, so every exited state (Z, X and the
// pre-3.14 x) reads as not running; a missing stat file leaves the process running.
func TestPidAliveReadsEveryExitedStateFromProc4287(t *testing.T) {
	pid := os.Getpid() // a live process: kill(0) answers
	for _, tc := range []struct {
		state string
		want  bool
	}{{"Z", false}, {"X", false}, {"x", false}, {"S", true}, {"R", true}} {
		root := t.TempDir()
		dir := filepath.Join(root, strconv.Itoa(pid))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(strconv.Itoa(pid)+" (helper) "+tc.state+" 1 1 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := pidAliveIn(pid, root); got != tc.want {
			t.Errorf("state %q: alive=%v, want %v", tc.state, got, tc.want)
		}
	}
	if !pidAliveIn(pid, t.TempDir()) {
		t.Error("no /proc entry (macOS): a live process stays alive")
	}
}

// L-F2: an unreadable request does not wedge the next reset: it is replaced, and --status then answers for the new one.
func TestUnreadableRequestIsReplacedByTheNextLaunch4287(t *testing.T) {
	h := &fakeHelpers4173{pid: 4242, token: map[int]string{4242: "T1"}, alive: map[int]bool{4242: true}}
	h.install(t)
	loc := bindingLoc{dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(loc.dir, resetRequestFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readResetStatus(loc); err == nil {
		t.Fatal("--status names an unreadable request as an error")
	}
	if got := launch4173(t, loc, req4173(cpOne, 0)); got != clearLaunched {
		t.Fatalf("the next reset starts a helper over an unreadable request: %v", got)
	}
	st, err := readResetStatus(loc)
	if err != nil || st.Outcome != resetPending || st.Checkpoint != cpOne {
		t.Fatalf("--status answers for the new request: %+v err=%v", st, err)
	}
}

// B-F5's neighbour: a stored record that cannot be read is replaced by the helper's, not trusted and not an error.
func TestCorruptStoredRecordIsReplacedByTheHelperRecord4287(t *testing.T) {
	loc := bindingLoc{dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(loc.dir, resetStatusFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := resetStatus{Version: 1, SessionID: "sess-1", Checkpoint: cpOne, StartedAt: time.Now().UTC(), Outcome: resetCleared}
	if err := recordClearResult(loc)(st); err != nil {
		t.Fatalf("a corrupt stored record is no reason to lose the helper's: %v", err)
	}
	got, err := readResetStatus(loc)
	if err != nil || got.Outcome != resetCleared || got.Checkpoint != cpOne {
		t.Fatalf("the helper's record stands: %+v err=%v", got, err)
	}
}
