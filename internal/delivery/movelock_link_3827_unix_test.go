//go:build unix

package delivery

import (
	"errors"
	"os"
	"path/filepath"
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
	if !errors.Is(err, unix.ELOOP) {
		t.Errorf("the refusal must come from the lock path's no-follow open (ELOOP), got: %v", err)
	}
}
