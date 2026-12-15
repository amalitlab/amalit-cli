//go:build !windows

package team

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func bind3898(t *testing.T) error {
	t.Helper()
	_, err := writeBinding(context.Background(), &binding{SessionID: "s1", WorkerID: "wkr1", WorkerName: "Iris"})
	return err
}

// hadron-cli#3898 F1: a working directory without read permission (mode 0300:
// write and search) cannot be opened as a handle. The refusal must say it is a
// permission problem with the directory, not only repeat "permission denied".
func TestCwdHandle3898UnreadableWorkingDirectoryIsNamedAsAPermissionProblem(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any directory")
	}
	fakeGit(t, "fatal: not a git repository (or any of the parent directories): .git")
	dir := filepath.Join(t.TempDir(), "cwd")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o300); err != nil { // #nosec G302 — the case under test
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) // #nosec G302 — so TempDir can clean up
	t.Chdir(dir)
	err := bind3898(t)
	assertCwdUsageError(t, true, err, "read or search permission")
}

// hadron-cli#3898 F2: the working directory deleted and recreated after
// locateBinding's last check (here at beforeCacheCreate) is the deleted one:
// the Mkdir finds nothing, and that is the working-directory refusal, not a
// bare "no such file" naming a path that exists again.
func TestCwdHandle3898DeleteAndRecreateAtTheLastCheckIsAWorkingDirectoryError(t *testing.T) {
	fakeGit(t, "fatal: not a git repository (or any of the parent directories): .git")
	cwd := filepath.Join(t.TempDir(), "cwd")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	restore := beforeCacheCreate
	t.Cleanup(func() { beforeCacheCreate = restore })
	done := false
	beforeCacheCreate = func(string) {
		if done {
			return
		}
		done = true
		if err := os.Remove(cwd); err != nil {
			t.Skipf("cannot remove the working directory here: %v", err)
		}
		if err := os.Mkdir(cwd, 0o700); err != nil {
			t.Error(err)
		}
	}
	err := bind3898(t)
	if !done {
		t.Fatal("the hook between the last check and the cache's creation never ran")
	}
	assertCwdUsageError(t, true, err, "deleted or moved")
	if _, serr := os.Lstat(filepath.Join(cwd, plainDirCacheName)); !errors.Is(serr, os.ErrNotExist) {
		t.Fatalf("the recreated directory must get no cache: %v", serr)
	}
}

// hadron-cli#3898 F3: the cache is created by name in the working directory,
// so a location that is not <dir>/plainDirCacheName is refused, not silently
// turned into a cache of that name in the working directory.
func TestCwdHandle3898ALocationThatIsNotTheCacheNameIsRefused(t *testing.T) {
	fakeGit(t, "fatal: not a git repository (or any of the parent directories): .git")
	cwd := t.TempDir()
	t.Chdir(cwd)
	loc := bindingLoc{dir: filepath.Join(cwd, "elsewhere"), plain: true}
	err := withBindingLockAt(loc, func(cacheHandle) error { return nil })
	if err == nil || !strings.Contains(err.Error(), plainDirCacheName) {
		t.Fatalf("a plain location not named %s must be refused: %v", plainDirCacheName, err)
	}
	if _, serr := os.Lstat(filepath.Join(cwd, plainDirCacheName)); !errors.Is(serr, os.ErrNotExist) {
		t.Fatalf("nothing may be created for a refused location: %v", serr)
	}
}

// hadron-cli#3898 F4: an interrupted openat is retried, as os.OpenFile does.
func TestCwdHandle3898InterruptedOpenIsRetried(t *testing.T) {
	dir := plainDir1391(t)
	restore := openatCache
	t.Cleanup(func() { openatCache = restore })
	// injected counts only the interruptions this test supplies; a real extra
	// one from the kernel must not fail a correct retry (#3914).
	const want = 2
	injected := 0
	openatCache = func(fd int, path string, flags int, mode uint32) (int, error) {
		if injected < want {
			injected++
			return -1, unix.EINTR
		}
		return restore(fd, path, flags, mode)
	}
	if err := bind3898(t); err != nil {
		t.Fatalf("an interrupted open must be retried, not surfaced: %v", err)
	}
	if injected != want {
		t.Fatalf("injected interruptions retried = %d, want %d: an interrupted open was surfaced or not retried", injected, want)
	}
	if _, serr := os.Stat(filepath.Join(dir, plainDirCacheName, bindingFileName)); serr != nil {
		t.Fatal(serr)
	}
}
