package delivery

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// moveTree is a worktree whose binding location is its own .git directory.
func moveTree(t *testing.T) (tree, lockPath string) {
	t.Helper()
	tree = t.TempDir()
	if err := os.Mkdir(filepath.Join(tree, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	return tree, filepath.Join(tree, ".git", moveLockFileName)
}

func mustHeld(t *testing.T, tree string, want bool, why string) {
	t.Helper()
	got, err := MoveLockHeld(tree)
	if err != nil {
		t.Fatalf("%s: MoveLockHeld: %v", why, err)
	}
	if got != want {
		t.Fatalf("%s: MoveLockHeld = %v, want %v", why, got, want)
	}
}

// Held means the kernel lock, never the file (hadron-cli#3809 acceptance 2, 4):
// a held lock is held, a released one is not, and the file every move leaves
// behind refuses nothing.
func TestMoveLockHeldIsTheKernelLockNotTheFile3809(t *testing.T) {
	tree, lockPath := moveTree(t)
	mustHeld(t, tree, false, "no move has run here")
	if _, err := os.Lstat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the probe must create nothing, found the lock file (err %v)", err)
	}

	release, err := LockMove(tree)
	if err != nil {
		t.Fatal(err)
	}
	mustHeld(t, tree, true, "a move run holds the lock")
	release()

	if _, err := os.Lstat(lockPath); err != nil {
		t.Fatalf("the move leaves its lock file behind; this test needs it: %v", err)
	}
	mustHeld(t, tree, false, "the move released the lock and left its file")
}

// The probe keeps nothing (acceptance 1, 3): after it, a move takes the lock
// at once.
func TestMoveLockHeldKeepsNoLock3809(t *testing.T) {
	tree, _ := moveTree(t)
	release, err := LockMove(tree)
	if err != nil {
		t.Fatal(err)
	}
	release() // leave the file
	mustHeld(t, tree, false, "released")
	old := moveLockWait
	moveLockWait = 0 // must not need any grace: nothing is held now
	t.Cleanup(func() { moveLockWait = old })
	release, err = LockMove(tree)
	if err != nil {
		t.Fatalf("a move after the probe must take the lock: %v", err)
	}
	release()
}

// A move that starts in the probe's instant is not refused (acceptance 3):
// LockMove waits out the probe's shared lock, and still refuses a real move.
func TestLockMoveOutlastsTheProbe3809(t *testing.T) {
	tree, _ := moveTree(t)
	release, err := LockMove(tree)
	if err != nil {
		t.Fatal(err)
	}
	release() // the probe reads only an existing file

	moved := make(chan error, 1)
	busy := make(chan struct{}, 1)
	lockBusyHook = func(name string) {
		if name == moveLockFileName {
			select {
			case busy <- struct{}{}:
			default:
			}
		}
	}
	moveProbeHook = func() {
		go func() {
			r, err := LockMove(tree)
			if err == nil {
				// Release before reporting, so the timed LockMove below
				// never meets this one (hadron-cli#3827 F3).
				r()
			}
			moved <- err
		}()
		select { // release the probe only once the move has met its lock
		case <-busy:
		case <-time.After(5 * time.Second):
			t.Error("the move never met the probe's lock")
		}
	}
	t.Cleanup(func() { moveProbeHook = nil; lockBusyHook = nil })
	mustHeld(t, tree, false, "nothing held before the probe")
	moveProbeHook = nil
	if err := <-moved; err != nil {
		t.Fatalf("a move that met the probe must wait it out, got: %v", err)
	}

	old := moveLockWait
	moveLockWait = 50 * time.Millisecond
	t.Cleanup(func() { moveLockWait = old })
	release, err = LockMove(tree)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := LockMove(tree); !errors.Is(err, ErrMoveLockBusy) {
		t.Fatalf("a second move run must still be refused, got: %v", err)
	}
}

// A plain directory whose cache was never made, and a tree with no binding
// location, have no move lock; the probe makes no cache.
func TestMoveLockHeldPlainAndNone3809(t *testing.T) {
	plain := t.TempDir()
	if !isPlainDir(plain) {
		t.Skip("this temp directory does not count as a plain worker directory")
	}
	mustHeld(t, plain, false, "a plain directory with no cache")
	if _, err := os.Lstat(filepath.Join(plain, plainCacheName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the probe must not create the plain cache (err %v)", err)
	}
	release, err := LockMove(plain)
	if err != nil {
		t.Fatal(err)
	}
	mustHeld(t, plain, true, "a move holds a plain directory's lock")
	release()
	mustHeld(t, plain, false, "released in a plain directory")

	mustHeld(t, filepath.Join(t.TempDir(), "absent"), false, "no binding location")
}

// A linked Git worktree (a .git pointer file) resolves the same lock for the
// move and the probe; a pointer that cannot be read, or that names nothing, is
// an error so the start fails closed (PR #3824 BLIND F5 at 7e498bce).
func TestMoveLockHeldLinkedWorktree3809(t *testing.T) {
	tree, gitdir := t.TempDir(), filepath.Join(t.TempDir(), "worktrees", "w")
	if err := os.MkdirAll(gitdir, 0o700); err != nil {
		t.Fatal(err)
	}
	pointer := filepath.Join(tree, ".git")
	if err := os.WriteFile(pointer, []byte("gitdir: "+gitdir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := LockMove(tree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(gitdir, moveLockFileName)); err != nil {
		t.Fatalf("the move lock lives in the pointed-to git dir: %v", err)
	}
	mustHeld(t, tree, true, "a move holds a linked worktree's lock")
	release()
	mustHeld(t, tree, false, "released in a linked worktree")

	if err := os.WriteFile(pointer, []byte("gitdir: "+filepath.Join(tree, "nowhere")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveLockHeld(tree); err == nil {
		t.Error("a pointer naming no directory must be an error")
	}

	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 pointer")
	}
	// Restore a pointer that names a real git dir first, so the only thing
	// wrong below is that it cannot be read (hadron-cli#3827 F4).
	if err := os.WriteFile(pointer, []byte("gitdir: "+gitdir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustHeld(t, tree, false, "a readable pointer to the real git dir")
	if err := os.Chmod(pointer, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(pointer, 0o600) })
	if _, err := MoveLockHeld(tree); err == nil {
		t.Error("an unreadable pointer must be an error")
	}
}
