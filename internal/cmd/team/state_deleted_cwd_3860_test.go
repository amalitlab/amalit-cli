//go:build !windows

package team

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// assertCwdUsageError pins the refusal a working directory that is gone
// gets: the cli#1969 F3 message, exit code Usage as the user sees it, never
// errNoWorktree (readers fall back on that as if there were simply no
// worktree), and, when want is set, the text that shows which check refused.
func assertCwdUsageError(t *testing.T, writable bool, err error, want string) {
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
	if want != "" && !strings.Contains(err.Error(), want) {
		t.Fatalf("writable=%v: want the refusal to say %q: %v", writable, want, err)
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
		assertCwdUsageError(t, writable, err, "")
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
			assertCwdUsageError(t, true, err, "")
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
			// Each case must be refused by its own check (Jane's BLIND F3).
			want := map[bool]string{false: "no longer exists", true: "now names a different directory"}[recreate]
			for _, writable := range []bool{false, true} {
				_, err := locateBinding(context.Background(), writable)
				assertCwdUsageError(t, writable, err, want)
			}
			_, err := writeBinding(context.Background(), &binding{SessionID: "s1", WorkerID: "wkr1", WorkerName: "Iris"})
			assertCwdUsageError(t, true, err, want)
			if _, serr := os.Lstat(filepath.Join(cwd, plainDirCacheName)); !errors.Is(serr, os.ErrNotExist) {
				t.Fatalf("no cache may be created under the old path: %v", serr)
			}
		})
	}
}

// replaceCwdDuringGit3860 makes the injected git call move the working
// directory away and create a different directory at its old path, the
// window between the first working-directory check and the cache's
// placement (Jane's BLIND F1). It returns the old path and where the real
// working directory went.
func replaceCwdDuringGit3860(t *testing.T) (oldPath, movedTo string) {
	t.Helper()
	root := t.TempDir()
	oldPath = filepath.Join(root, "cwd")
	movedTo = filepath.Join(root, "moved")
	if err := os.Mkdir(oldPath, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(oldPath)
	t.Setenv(GitDirEnv, "")
	t.Cleanup(SetGitDirRunner(func(context.Context) ([]byte, []byte, error) {
		if _, err := os.Stat(movedTo); err != nil {
			if err := os.Rename(oldPath, movedTo); err != nil {
				t.Error(err)
			}
			if err := os.Mkdir(oldPath, 0o700); err != nil {
				t.Error(err)
			}
		}
		return nil, []byte("fatal: not a git repository (or any of the parent directories): .git\n"), errors.New("exit status 128")
	}))
	return oldPath, movedTo
}

// hadron-cli#3860, Jane's BLIND F1: a directory that replaces the working
// directory while git runs never gets the cache. With getwd answering the old
// path (macOS), the second check refuses; with the real getwd the cache goes
// in the directory the process is really in, wherever it moved.
func TestDeletedCwd3860ReplacedDuringGitGetsNoCache(t *testing.T) {
	t.Run("macos-getwd", func(t *testing.T) {
		oldPath, _ := replaceCwdDuringGit3860(t)
		macOSGetwd3860(t, oldPath)
		_, err := writeBinding(context.Background(), &binding{SessionID: "s1", WorkerID: "wkr1", WorkerName: "Iris"})
		assertCwdUsageError(t, true, err, "now names a different directory")
		if _, serr := os.Lstat(filepath.Join(oldPath, plainDirCacheName)); !errors.Is(serr, os.ErrNotExist) {
			t.Fatalf("the replacement directory must get no cache: %v", serr)
		}
	})
	t.Run("real-getwd", func(t *testing.T) {
		// hadron-cli#3876 (Jane's F5, George's F1 on #3871): a bind is
		// attempted, and either it is refused because the path names a
		// different directory, or the cache is created in the directory the
		// process is really in. Never in the replacement.
		oldPath, movedTo := replaceCwdDuringGit3860(t)
		_, err := writeBinding(context.Background(), &binding{SessionID: "s1", WorkerID: "wkr1", WorkerName: "Iris"})
		if err != nil {
			assertCwdUsageError(t, true, err, "now names a different directory")
		} else if st, serr := os.Lstat(filepath.Join(movedTo, plainDirCacheName)); serr != nil || !st.IsDir() {
			t.Fatalf("a bind that succeeds must create the cache in the real working directory %s: %v", movedTo, serr)
		}
		if _, serr := os.Lstat(filepath.Join(oldPath, plainDirCacheName)); !errors.Is(serr, os.ErrNotExist) {
			t.Fatalf("the replacement directory must get no cache: %v", serr)
		}
	})
}

// hadron-cli#3860, Jane's BLIND F2: a path that cannot be looked up for
// another reason (here, permission) is reported with that reason, not as a
// deleted directory.
func TestDeletedCwd3860InaccessiblePathIsNotCalledDeleted(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	fakeGit(t, "fatal: not a git repository (or any of the parent directories): .git")
	t.Chdir(t.TempDir())
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) }) // #nosec G302 — restore so TempDir cleanup can remove it
	macOSGetwd3860(t, filepath.Join(locked, "cwd"))
	_, err := locateBinding(context.Background(), false)
	assertCwdUsageError(t, false, err, "")
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("the lookup's own error must be kept: %v", err)
	}
	if strings.Contains(err.Error(), "deleted") || strings.Contains(err.Error(), "no longer exists") {
		t.Fatalf("a permission failure is not a deleted directory: %v", err)
	}
}
