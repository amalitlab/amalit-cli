package delivery

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// An Lstat failure on the binding location is reported by the lock taker as
// itself, wrapped, not as "not a plain directory" (hadron-cli#3837), the same
// as the move-lock probe since #3827: a permission error must read as a
// permission error, from the taker's own Lstat of the git dir.
func TestLockBindingReportsTheLstatError3837(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mode bits do not deny a directory search on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root searches a mode-000 directory")
	}
	base, tree := t.TempDir(), t.TempDir()
	worktrees := filepath.Join(base, "worktrees")
	gitdir := filepath.Join(worktrees, "w")
	if err := os.MkdirAll(gitdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: "+gitdir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := LockBinding(tree, 0)
	if err != nil {
		t.Fatalf("a readable linked worktree must lock cleanly before the search is denied: %v", err)
	}
	release()
	if err := os.Chmod(worktrees, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(worktrees, 0o700); err != nil {
			t.Errorf("restoring %s for cleanup: %v", worktrees, err)
		}
	})

	release, err = LockBinding(tree, 0)
	if err == nil {
		release()
		t.Fatal("an unsearchable binding location must be an error, so the lock fails closed")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the Lstat error must be wrapped (errors.Is ErrPermission), got: %v", err)
	}
	var pe *fs.PathError
	if !errors.As(err, &pe) || pe.Op != "lstat" || pe.Path != gitdir {
		t.Errorf("the error must be the taker's lstat of %s, got: %v (%#v)", gitdir, err, pe)
	}
	if !strings.Contains(err.Error(), "session binding lock was not taken because checking the session binding location failed") {
		t.Errorf("the error must come from the taker's binding-location check, got: %v", err)
	}
	if strings.Contains(err.Error(), "not a plain directory") {
		t.Errorf("a permission error is not a not-a-directory refusal, got: %v", err)
	}
}

// A binding directory that is a symlink keeps the taker's clear
// not-a-directory refusal (hadron-cli#3837): the no-follow open behind it
// would also refuse, but with a less direct message.
func TestLockBindingLinkedGitDirSaysNotAPlainDirectory3837(t *testing.T) {
	tree, real := t.TempDir(), t.TempDir()
	if err := os.Symlink(real, filepath.Join(tree, ".git")); err != nil {
		// ERROR_PRIVILEGE_NOT_HELD: Windows without the symlink privilege.
		if runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(1314)) {
			t.Skipf("creating a symlink needs a privilege here: %v", err)
		}
		t.Fatal(err)
	}
	release, err := LockBinding(tree, 0)
	if err == nil {
		release()
		t.Fatal("a symlinked binding directory must be refused, so the lock fails closed")
	}
	if !strings.Contains(err.Error(), "not a plain directory") {
		t.Errorf("a linked binding directory keeps the not-a-directory message, got: %v", err)
	}
	if _, serr := os.Lstat(filepath.Join(real, bindingLockFileName)); !errors.Is(serr, fs.ErrNotExist) {
		t.Errorf("no lock file may be created through the link (err %v)", serr)
	}
}
