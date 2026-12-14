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

// An Lstat failure on the binding location is reported as itself, wrapped,
// not as "not a plain directory" (hadron-cli#3827 F2): a permission error
// must read as a permission error, from the probe's own Lstat of the git dir.
func TestMoveLockHeldReportsTheLstatError3827(t *testing.T) {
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
	mustHeld(t, tree, false, "a readable linked worktree, before the search is denied")
	if err := os.Chmod(worktrees, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(worktrees, 0o700); err != nil {
			t.Errorf("restoring %s for cleanup: %v", worktrees, err)
		}
	})

	_, err := MoveLockHeld(tree)
	if err == nil {
		t.Fatal("an unsearchable binding location must be an error, so the start fails closed")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the Lstat error must be wrapped (errors.Is ErrPermission), got: %v", err)
	}
	var pe *fs.PathError
	if !errors.As(err, &pe) || pe.Op != "lstat" || pe.Path != gitdir {
		t.Errorf("the error must be the probe's lstat of %s, got: %v (%#v)", gitdir, err, pe)
	}
	if strings.Contains(err.Error(), "not a plain directory") {
		t.Errorf("a permission error is not a not-a-directory refusal, got: %v", err)
	}
}

// A binding directory that is a symlink is refused as not a plain directory
// (hadron-cli#3827 F5, and F2's kept message).
func TestMoveLockHeldRefusesALinkedBindingDir3827(t *testing.T) {
	tree, real := t.TempDir(), t.TempDir()
	if _, err := MoveLockHeld(real); err != nil {
		t.Fatalf("the link target alone must probe cleanly: %v", err)
	}
	if err := os.Symlink(real, filepath.Join(tree, ".git")); err != nil {
		// ERROR_PRIVILEGE_NOT_HELD: Windows without Developer Mode or the
		// symlink privilege. Any other setup failure is a broken fixture.
		if runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(1314)) {
			t.Skipf("creating a symlink needs a privilege here: %v", err)
		}
		t.Fatal(err)
	}
	_, err := MoveLockHeld(tree)
	if err == nil {
		t.Fatal("a symlinked binding directory must be an error, so the start fails closed")
	}
	if !strings.Contains(err.Error(), "not a plain directory") {
		t.Errorf("a linked binding directory keeps the not-a-directory message, got: %v", err)
	}
}
