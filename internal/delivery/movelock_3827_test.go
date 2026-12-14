package delivery

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// An Lstat failure on the binding location is reported as itself, wrapped,
// not as "not a plain directory" (hadron-cli#3827 F2): a permission error
// must read as a permission error.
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
	if err := os.Chmod(worktrees, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(worktrees, 0o700) })

	_, err := MoveLockHeld(tree)
	if err == nil {
		t.Fatal("an unsearchable binding location must be an error, so the start fails closed")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the Lstat error must be wrapped (errors.Is ErrPermission), got: %v", err)
	}
	if strings.Contains(err.Error(), "not a plain directory") {
		t.Errorf("a permission error is not a not-a-directory refusal, got: %v", err)
	}
}

// A symlink at the lock path is refused, never followed (hadron-cli#3827 F5).
func TestMoveLockHeldRefusesALinkAtTheLockPath3827(t *testing.T) {
	tree, lockPath := moveTree(t)
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, lockPath); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	if _, err := MoveLockHeld(tree); err == nil {
		t.Fatal("a symlink at the lock path must be an error, so the start fails closed")
	}
}

// A binding directory that is a symlink is refused as not a plain directory
// (hadron-cli#3827 F5, and F2's kept message).
func TestMoveLockHeldRefusesALinkedBindingDir3827(t *testing.T) {
	tree, real := t.TempDir(), t.TempDir()
	if err := os.Symlink(real, filepath.Join(tree, ".git")); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	_, err := MoveLockHeld(tree)
	if err == nil {
		t.Fatal("a symlinked binding directory must be an error, so the start fails closed")
	}
	if !strings.Contains(err.Error(), "not a plain directory") {
		t.Errorf("a linked binding directory keeps the not-a-directory message, got: %v", err)
	}
}
