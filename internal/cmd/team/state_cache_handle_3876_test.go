//go:build !windows

package team

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// hadron-cli#3876: the working directory is replaced at the last moment,
// after locateBinding's final check and before the plain-directory cache is
// created. The replacement at the old path must get no cache, and the cache is
// created in the directory the process is really in, wherever it was moved
// (the outcome on Linux and on macOS; a refusal of every such bind is a
// regression, hadron-cli#3898 F5).
func TestCacheHandle3876ReplacementAfterTheLastCheckGetsNoCache(t *testing.T) {
	fakeGit(t, "fatal: not a git repository (or any of the parent directories): .git")
	root := t.TempDir()
	oldPath := filepath.Join(root, "cwd")
	movedTo := filepath.Join(root, "moved")
	if err := os.Mkdir(oldPath, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(oldPath)
	restore := beforeCacheCreate
	t.Cleanup(func() { beforeCacheCreate = restore })
	swapped := false
	beforeCacheCreate = func(string) {
		if swapped {
			return
		}
		swapped = true
		if err := os.Rename(oldPath, movedTo); err != nil {
			t.Error(err)
		}
		if err := os.Mkdir(oldPath, 0o700); err != nil {
			t.Error(err)
		}
	}
	_, err := writeBinding(context.Background(), &binding{SessionID: "s1", WorkerID: "wkr1", WorkerName: "Iris"})
	if !swapped {
		t.Fatal("the hook between the last check and the cache's creation never ran")
	}
	if _, serr := os.Lstat(filepath.Join(oldPath, plainDirCacheName)); !errors.Is(serr, os.ErrNotExist) {
		t.Fatalf("the replacement at the old path must get no cache: %v (bind error: %v)", serr, err)
	}
	if err != nil {
		t.Fatalf("a working directory that was only moved still exists: the bind must succeed in it, not be refused: %v", err)
	}
	st, serr := os.Lstat(filepath.Join(movedTo, plainDirCacheName))
	if serr != nil || !st.IsDir() {
		t.Fatalf("the bind must create the cache in the real working directory %s: %v", movedTo, serr)
	}
	b, rerr := readBindingAt(filepath.Join(movedTo, plainDirCacheName, bindingFileName))
	if rerr != nil || b == nil || b.WorkerName != "Iris" {
		t.Fatalf("the binding must be in the real working directory's cache: %+v %v", b, rerr)
	}
}

// hadron-cli#3876: the cache is now reached through a handle on the working
// directory, and os.Root follows a symlink that stays inside it. A cache
// swapped at the chmod for a symlink to a sibling directory INSIDE the working
// directory must still be refused, its target's mode unchanged and nothing
// written into it (the in-root case of Jibril's BLIND P2 on #2229).
func TestCacheHandle3876InRootSymlinkSwapBeforeTheChmodChangesNothing(t *testing.T) {
	dir := plainDir1391(t)
	sibling := filepath.Join(dir, "sibling")
	if err := os.Mkdir(sibling, 0o755); err != nil { // #nosec G301 — the shared directory under test
		t.Fatal(err)
	}
	if err := os.Chmod(sibling, 0o755); err != nil { // #nosec G302 — umask-proof
		t.Fatal(err)
	}
	cache := filepath.Join(dir, plainDirCacheName)
	restore := beforeCacheChmod
	t.Cleanup(func() { beforeCacheChmod = restore })
	beforeCacheChmod = func(string) {
		if err := os.RemoveAll(cache); err != nil {
			t.Error(err)
			return
		}
		if err := os.Symlink("sibling", cache); err != nil {
			t.Error(err)
		}
	}
	_, err := writeBinding(context.Background(), &binding{SessionID: "s1", WorkerID: "wkr1", WorkerName: "Iris"})
	if err == nil {
		t.Fatal("a cache swapped for an in-root symlink at the chmod must refuse the bind")
	}
	if st, serr := os.Stat(sibling); serr != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("the target's mode must be unchanged: %v %v", st, serr)
	}
	if ents, _ := os.ReadDir(sibling); len(ents) != 0 {
		t.Fatalf("nothing may be written through the link: %v", ents)
	}
}
