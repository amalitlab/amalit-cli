//go:build unix

package delivery

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"
)

// A symlink at the lock path is refused, never followed (hadron-cli#3827 F5):
// the probe reads this tree cleanly until the link is put at the lock path,
// and then fails on that open (ELOOP from O_NOFOLLOW).
func TestMoveLockHeldRefusesALinkAtTheLockPath3827(t *testing.T) {
	tree, lockPath := moveTree(t)
	release, err := LockMove(tree)
	if err != nil {
		t.Fatal(err)
	}
	release()
	mustHeld(t, tree, false, "the real lock file, before the link")

	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, lockPath); err != nil {
		t.Fatal(err)
	}
	_, err = MoveLockHeld(tree)
	if err == nil {
		t.Fatal("a symlink at the lock path must be an error, so the start fails closed")
	}
	if want := noFollowErrno(); !errors.Is(err, want) {
		t.Errorf("the refusal must come from the lock path's no-follow open (%v), got: %v", want, err)
	}
}

// noFollowErrno is what open(2) with O_NOFOLLOW returns for a symlink: ELOOP
// per POSIX (Linux, macOS, OpenBSD), EMLINK on FreeBSD, NetBSD and DragonFly.
func noFollowErrno() error {
	switch runtime.GOOS {
	case "freebsd", "netbsd", "dragonfly":
		return unix.EMLINK
	}
	return unix.ELOOP
}
