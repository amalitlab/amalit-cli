package config

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// #4158 item 2: a holder that never lets go (a keychain unlock prompt, a
// stopped process) must not hang every other amalit process. Past LockWait the
// function does not run, and the error names the lock file.
func TestWithLockGivesUpAfterTheWaitAndNamesTheLock4158(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := EnsureDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".lock")
	held := flock.New(path)
	if err := held.Lock(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Unlock() }()

	prev := LockWait
	LockWait = 150 * time.Millisecond
	defer func() { LockWait = prev }()

	ran := false
	start := time.Now()
	err = WithLock(func() error { ran = true; return nil })
	if ran {
		t.Fatal("fn ran without the lock")
	}
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("error %v does not name the lock %s", err, path)
	}
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("error %v does not wrap ErrLockTimeout", err)
	}
	if code := exitcode.FromError(err); code != exitcode.Conflict {
		t.Fatalf("error %v is exit %d, want %d", err, code, exitcode.Conflict)
	}
	if d := time.Since(start); d < 100*time.Millisecond || d > 5*time.Second {
		t.Fatalf("waited %s, want about %s", d, LockWait)
	}
}

// A holder that lets go inside the wait is waited for: the bound is not a
// refusal of a short wait.
func TestWithLockWaitsForAHolderThatLetsGo4158(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := EnsureDir()
	if err != nil {
		t.Fatal(err)
	}
	held := flock.New(filepath.Join(dir, ".lock"))
	if err := held.Lock(); err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(100 * time.Millisecond); _ = held.Unlock() }()
	ran := false
	if err := WithLock(func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("ran=%v err=%v", ran, err)
	}
}
