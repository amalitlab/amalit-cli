//go:build !windows

package team

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// cli#4763 (git removal leftovers; conditions 2 and 4 of the gate): a plain directory's binding cache goes through the same
// kind of checks a worktree's git dir gets from git, so a directory another user owns or can write never supplies an identity,
// and only the CURRENT directory's cache is ever read.

const plantedBinding4763 = `{"sessionId":"sess-planted","workerId":"w-planted","workerName":"Planted","workerRole":"r","appId":"a","prNumbers":[]}`

// plantCache4763 writes a cache in dir with the given modes and returns its directory.
func plantCache4763(t *testing.T, dir string, dirMode, fileMode os.FileMode) string {
	t.Helper()
	cache := filepath.Join(dir, PlainDirCacheName)
	if err := os.Mkdir(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, BindingFileName), []byte(plantedBinding4763), 0o600); err != nil { // #nosec G306 — a test fixture
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(cache, BindingFileName), fileMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cache, dirMode); err != nil {
		t.Fatal(err)
	}
	return cache
}

func readOutcome4763(t *testing.T) (*binding, error) {
	t.Helper()
	b, _, err := readBindingFile(context.Background())
	return b, err
}

// The control: an owner-only cache is read, so every refusal below is the check's and not a broken fixture.
func TestPlainCacheOwnedByTheCallerIsRead4763(t *testing.T) {
	dir := plainDir1391(t)
	plantCache4763(t, dir, 0o700, 0o600)
	b, err := readOutcome4763(t)
	if err != nil || b == nil || b.SessionID != "sess-planted" {
		t.Fatalf("a cache of the caller's own must be read: %+v %v", b, err)
	}
}

// One test per check: each refused cache reads as NO binding (errNoWorktree, so a reader's fallbacks apply and the planted worker
// is never acted as), with the reason in the message.
func TestPlainCacheThatIsNotTrustedIsNeverRead4763(t *testing.T) {
	cases := map[string]struct {
		plant func(t *testing.T, dir string)
		want  string
	}{
		"directory writable by group":          {func(t *testing.T, dir string) { plantCache4763(t, dir, 0o770, 0o600) }, "can be written by group or others"},
		"directory writable by others":         {func(t *testing.T, dir string) { plantCache4763(t, dir, 0o777, 0o600) }, "can be written by group or others"},
		"directory writable by others only":    {func(t *testing.T, dir string) { plantCache4763(t, dir, 0o702, 0o600) }, "can be written by group or others"},
		"binding file writable by others only": {func(t *testing.T, dir string) { plantCache4763(t, dir, 0o700, 0o602) }, "can be written by group or others"},
		"binding path is a directory": {func(t *testing.T, dir string) {
			cache := plantCache4763(t, dir, 0o700, 0o600)
			_ = os.Remove(filepath.Join(cache, BindingFileName))
			if err := os.Mkdir(filepath.Join(cache, BindingFileName), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "is not a regular file"},
		"binding path is a FIFO": {func(t *testing.T, dir string) {
			cache := plantCache4763(t, dir, 0o700, 0o600)
			_ = os.Remove(filepath.Join(cache, BindingFileName))
			if err := syscall.Mkfifo(filepath.Join(cache, BindingFileName), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "is not a regular file"},
		"binding file writable by group":  {func(t *testing.T, dir string) { plantCache4763(t, dir, 0o700, 0o660) }, "can be written by group or others"},
		"binding file writable by others": {func(t *testing.T, dir string) { plantCache4763(t, dir, 0o700, 0o666) }, "can be written by group or others"},
		"directory is a symbolic link": {func(t *testing.T, dir string) {
			elsewhere := t.TempDir()
			plantCache4763(t, elsewhere, 0o700, 0o600)
			if err := os.Symlink(filepath.Join(elsewhere, PlainDirCacheName), filepath.Join(dir, PlainDirCacheName)); err != nil {
				t.Fatal(err)
			}
		}, "is a symbolic link"},
		"binding file is a symbolic link": {func(t *testing.T, dir string) {
			cache := plantCache4763(t, dir, 0o700, 0o600)
			target := filepath.Join(t.TempDir(), "elsewhere.json")
			if err := os.WriteFile(target, []byte(plantedBinding4763), 0o600); err != nil { // #nosec G306 — a test fixture
				t.Fatal(err)
			}
			_ = os.Remove(filepath.Join(cache, BindingFileName))
			if err := os.Symlink(target, filepath.Join(cache, BindingFileName)); err != nil {
				t.Fatal(err)
			}
		}, "is a symbolic link"},
		"owned by another user": {func(t *testing.T, dir string) {
			plantCache4763(t, dir, 0o700, 0o600)
			t.Cleanup(SetCacheEuid(func() int { return os.Geteuid() + 1 }))
		}, "is owned by another user"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := plainDir1391(t)
			c.plant(t, dir)
			b, err := readOutcome4763(t)
			if b != nil {
				t.Fatalf("an untrusted cache must never supply a binding, got %+v", b)
			}
			if !errors.Is(err, errNoWorktree) || err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "not trusted") {
				t.Errorf("want errNoWorktree naming %q, got: %v", c.want, err)
			}
		})
	}
}

// A bind repairs a mode it can (the directory's), but never trusts a link or another owner.
func TestPlainCacheBindRepairsAModeButRefusesALinkOrAnotherOwner4763(t *testing.T) {
	dir := plainDir1391(t)
	plantCache4763(t, dir, 0o770, 0o600)
	if _, err := locateBinding(context.Background(), true); err != nil {
		t.Errorf("a group-writable directory of the caller's own is tightened by the bind, not refused: %v", err)
	}
	// The bind's write, through the real writer: the directory is tightened and the binding replaced at 0600, so the next
	// (strict) read trusts what the bind left, even when the file it found was group-writable (BLIND F1).
	if err := os.Chmod(filepath.Join(dir, PlainDirCacheName, BindingFileName), 0o660); err != nil {
		t.Fatal(err)
	}
	if _, err := writeBinding(context.Background(), &binding{SessionID: "sess-new", WorkerID: "w-planted", WorkerName: "Planted", PRNumbers: []int{}}); err != nil {
		t.Fatalf("the bind's write: %v", err)
	}
	di, _ := os.Stat(filepath.Join(dir, PlainDirCacheName))
	fi, _ := os.Stat(filepath.Join(dir, PlainDirCacheName, BindingFileName))
	if di.Mode().Perm() != 0o700 || fi.Mode().Perm() != 0o600 {
		t.Errorf("after a bind the directory is 0700 and the binding 0600, got %v and %v", di.Mode().Perm(), fi.Mode().Perm())
	}
	if b, err := readOutcome4763(t); err != nil || b == nil || b.SessionID != "sess-new" {
		t.Errorf("the strict read must trust what a bind left: %+v %v", b, err)
	}
	dir2 := plainDir1391(t)
	plantCache4763(t, dir2, 0o700, 0o600)
	t.Cleanup(SetCacheEuid(func() int { return os.Geteuid() + 1 }))
	if _, err := locateBinding(context.Background(), true); err == nil || !strings.Contains(err.Error(), "owned by another user") {
		t.Errorf("a bind must refuse a cache another user owns: %v", err)
	}
}

// Condition 4: a plain-directory worker never picks up the binding of a parent directory.
func TestPlainDirectoryNeverReadsAParentsBinding4763(t *testing.T) {
	parent := plainDir1391(t)
	plantCache4763(t, parent, 0o700, 0o600)
	child := filepath.Join(parent, "sub", "deeper")
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(child)
	b, err := readOutcome4763(t)
	if b != nil || !errors.Is(err, errNoWorktree) {
		t.Fatalf("a parent directory's cache must not be used: %+v %v", b, err)
	}
}

// Item 2: the reset hook's worktree is the plain directory itself (symlinks resolved) where git has no top level.
func TestClearWorktreeInAPlainDirectoryIsTheDirectory4763(t *testing.T) {
	dir := plainDir1391(t)
	t.Setenv("PATH", t.TempDir()) // no git binary: the first git call fails as it does on a host without git
	got, err := clearWorktree(context.Background())
	want, _ := filepath.EvalSymlinks(dir)
	if err != nil || got != want {
		t.Fatalf("want %q, got %q (%v)", want, got, err)
	}
}

// A git failure that is NOT "not a git repository" stays the error it was: a real checkout is never read as a plain directory.
func TestClearWorktreeKeepsAnyOtherGitFailure4763(t *testing.T) {
	t.Chdir(t.TempDir())
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho \"fatal: detected dubious ownership\" >&2\nexit 128\n"), 0o700); err != nil { // #nosec G306 — a test shim must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv(GitDirEnv, "")
	got, err := clearWorktree(context.Background())
	if err == nil {
		t.Fatalf("a git failure other than 'not a git repository' must stay an error, got %q", got)
	}
}

// The descriptor read judges what it opened: the same refusals as the path check, so a swap after the check is still caught.
func TestReadTrustedPlainBindingJudgesWhatItOpened4763(t *testing.T) {
	cases := map[string]struct {
		plant func(t *testing.T, dir string)
		want  string
	}{
		"trusted":            {func(t *testing.T, dir string) { plantCache4763(t, dir, 0o700, 0o600) }, ""},
		"file writable":      {func(t *testing.T, dir string) { plantCache4763(t, dir, 0o700, 0o660) }, "written by group or others"},
		"directory writable": {func(t *testing.T, dir string) { plantCache4763(t, dir, 0o770, 0o600) }, "written by group or others"},
		"file is a link": {func(t *testing.T, dir string) {
			cache := plantCache4763(t, dir, 0o700, 0o600)
			_ = os.Remove(filepath.Join(cache, BindingFileName))
			_ = os.Symlink("/etc/hostname", filepath.Join(cache, BindingFileName))
		}, "symbolic link"},
		"directory is a link": {func(t *testing.T, dir string) {
			elsewhere := t.TempDir()
			plantCache4763(t, elsewhere, 0o700, 0o600)
			_ = os.Symlink(filepath.Join(elsewhere, PlainDirCacheName), filepath.Join(dir, PlainDirCacheName))
		}, "symbolic link"},
		"another owner": {func(t *testing.T, dir string) {
			plantCache4763(t, dir, 0o700, 0o600)
			t.Cleanup(SetCacheEuid(func() int { return os.Geteuid() + 1 }))
		}, "owned by another user"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			c.plant(t, dir)
			data, err := readTrustedPlainBinding(filepath.Join(dir, PlainDirCacheName))
			if c.want == "" {
				if err != nil || !strings.Contains(string(data), "sess-planted") {
					t.Fatalf("a trusted cache is read: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("want a refusal naming %q, got %v", c.want, err)
			}
		})
	}
	if _, err := readTrustedPlainBinding(filepath.Join(t.TempDir(), PlainDirCacheName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no cache is os.ErrNotExist, got %v", err)
	}
}
