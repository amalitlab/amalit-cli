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
// created. The replacement at the old path must get no cache: the bind is
// refused as a working-directory error, or the cache is created in the
// directory the process is really in, wherever it was moved.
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
		assertCwdUsageError(t, true, err, "")
		return
	}
	st, serr := os.Lstat(filepath.Join(movedTo, plainDirCacheName))
	if serr != nil || !st.IsDir() {
		t.Fatalf("a bind that succeeds must create the cache in the real working directory %s: %v", movedTo, serr)
	}
	b, rerr := readBindingAt(filepath.Join(movedTo, plainDirCacheName, bindingFileName))
	if rerr != nil || b == nil || b.WorkerName != "Iris" {
		t.Fatalf("the binding must be in the real working directory's cache: %+v %v", b, rerr)
	}
}
