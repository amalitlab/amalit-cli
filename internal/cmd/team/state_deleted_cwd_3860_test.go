//go:build !windows

package team

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// assertWorkingDirRefusal3860 pins the refusal a deleted working directory
// gets: the cli#1969 F3 message, exit code Usage, and never errNoWorktree
// (readers fall back on that as if there were simply no worktree).
func assertWorkingDirRefusal3860(t *testing.T, writable bool, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "cannot determine the working directory") {
		t.Fatalf("writable=%v: a deleted cwd must be named as such: %v", writable, err)
	}
	if errors.Is(err, errNoWorktree) {
		t.Fatalf("writable=%v: a deleted cwd is not 'no worktree': %v", writable, err)
	}
	if code := exitcode.FromError(err); code != exitcode.Usage {
		t.Fatalf("writable=%v: exit code %d, want Usage (%d): %v", writable, code, exitcode.Usage, err)
	}
}

// deletedAndRecreatedCwd3860 makes the working directory a directory that
// was deleted and then created again at the same path, and returns that path.
// The process's cwd is the deleted one; the path names a different directory.
func deletedAndRecreatedCwd3860(t *testing.T) string {
	t.Helper()
	cwd := filepath.Join(t.TempDir(), "cwd")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	if err := os.Remove(cwd); err != nil {
		t.Skipf("cannot remove the working directory here: %v", err)
	}
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	return cwd
}

// hadron-cli#3860 acceptance 2: a working directory deleted and recreated at
// the same path is still the deleted one. A check that only stats the path
// would find the new directory and read it as a live plain directory.
func TestDeletedCwd3860RecreatedAtTheSamePathIsStillDeleted(t *testing.T) {
	fakeGit(t, "fatal: not a git repository (or any of the parent directories): .git")
	deletedAndRecreatedCwd3860(t)
	for _, writable := range []bool{false, true} {
		_, err := locateBinding(context.Background(), writable)
		assertWorkingDirRefusal3860(t, writable, err)
	}
}

// hadron-cli#3860 acceptance 3: a binding write from a deleted plain working
// directory is refused with the working-directory error, and no cache is
// created under the old path, not even in a directory recreated there.
func TestDeletedCwd3860BindingWriteCreatesNoCache(t *testing.T) {
	for _, recreate := range []bool{false, true} {
		t.Run(map[bool]string{false: "deleted", true: "recreated"}[recreate], func(t *testing.T) {
			fakeGit(t, "fatal: not a git repository (or any of the parent directories): .git")
			var cwd string
			if recreate {
				cwd = deletedAndRecreatedCwd3860(t)
			} else {
				cwd = t.TempDir()
				t.Chdir(cwd)
				if err := os.Remove(cwd); err != nil {
					t.Skipf("cannot remove the working directory here: %v", err)
				}
			}
			_, err := writeBinding(context.Background(), &binding{SessionID: "s1", WorkerID: "wkr1", WorkerName: "Iris"})
			assertWorkingDirRefusal3860(t, true, err)
			if _, serr := os.Lstat(filepath.Join(cwd, plainDirCacheName)); !errors.Is(serr, os.ErrNotExist) {
				t.Fatalf("no cache may be created under the old path: %v", serr)
			}
		})
	}
}

// hadron-cli#3860 acceptance 4: GitDirEnv names the directory outright, so a
// deleted working directory is not checked and the named directory is used.
func TestDeletedCwd3860GitDirEnvSkipsTheCheck(t *testing.T) {
	gitDir := t.TempDir()
	t.Setenv(GitDirEnv, gitDir)
	deletedAndRecreatedCwd3860(t)
	for _, writable := range []bool{false, true} {
		loc, err := locateBinding(context.Background(), writable)
		if err != nil || loc.dir != gitDir || loc.plain {
			t.Fatalf("writable=%v: GitDirEnv must be used with no cwd check: %+v %v", writable, loc, err)
		}
	}
}

// hadron-cli#3860 acceptance 4: a live non-git directory still reads as no
// worktree, and a binding write still gets its cache there.
func TestDeletedCwd3860LivePlainDirectoryIsUnchanged(t *testing.T) {
	dir := plainDir1391(t)
	if _, err := locateBinding(context.Background(), false); !errors.Is(err, errNoWorktree) {
		t.Fatalf("a live plain directory with no cache must read as errNoWorktree: %v", err)
	}
	loc, err := locateBinding(context.Background(), true)
	if err != nil || !loc.plain || loc.dir != filepath.Join(dir, plainDirCacheName) {
		// t.Chdir may record a path that resolves differently (macOS
		// /private/var); compare by identity before failing.
		if err == nil && loc.plain && sameDir3860(t, filepath.Dir(loc.dir), dir) {
			return
		}
		t.Fatalf("a binding write in a live plain directory gets its cache there: %+v %v", loc, err)
	}
}

func sameDir3860(t *testing.T, a, b string) bool {
	t.Helper()
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(sa, sb)
}

// macOSGetwd3860 makes getwd behave as it does on macOS for a deleted working
// directory: it returns the old path instead of failing. On Linux this is the
// only way CI exercises the path and identity check; on darwin it is what
// os.Getwd does anyway.
func macOSGetwd3860(t *testing.T, oldPath string) {
	t.Helper()
	restore := getwd
	t.Cleanup(func() { getwd = restore })
	getwd = func() (string, error) { return oldPath, nil }
}

// hadron-cli#3860 on every platform: with getwd answering the old path, as
// macOS does, a deleted working directory and one recreated at the same path
// are both refused, for a read and a binding write, and no cache is created.
func TestDeletedCwd3860MacOSGetwdModel(t *testing.T) {
	for _, recreate := range []bool{false, true} {
		t.Run(map[bool]string{false: "deleted", true: "recreated"}[recreate], func(t *testing.T) {
			fakeGit(t, "fatal: not a git repository (or any of the parent directories): .git")
			var cwd string
			if recreate {
				cwd = deletedAndRecreatedCwd3860(t)
			} else {
				cwd = t.TempDir()
				t.Chdir(cwd)
				if err := os.Remove(cwd); err != nil {
					t.Skipf("cannot remove the working directory here: %v", err)
				}
			}
			macOSGetwd3860(t, cwd)
			for _, writable := range []bool{false, true} {
				_, err := locateBinding(context.Background(), writable)
				assertWorkingDirRefusal3860(t, writable, err)
			}
			_, err := writeBinding(context.Background(), &binding{SessionID: "s1", WorkerID: "wkr1", WorkerName: "Iris"})
			assertWorkingDirRefusal3860(t, true, err)
			if _, serr := os.Lstat(filepath.Join(cwd, plainDirCacheName)); !errors.Is(serr, os.ErrNotExist) {
				t.Fatalf("no cache may be created under the old path: %v", serr)
			}
		})
	}
}
