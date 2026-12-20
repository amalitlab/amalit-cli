package config

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// LockWait is how long WithLock waits for another amalit process to release the
// config lock before it gives up. The holders are short (a file write, a
// keychain call), but a keychain call can block on an unlock prompt, and
// without a bound every other amalit process would hang behind it (#4158).
//
// Exported so a test can shorten it; nothing else changes it.
var LockWait = 30 * time.Second

// ErrLockTimeout is what a WithLock that waited LockWait wraps, so a caller
// that must not carry on without the lock (a credential read) can tell it from
// any other failure.
var ErrLockTimeout = errors.New("config lock wait timed out")

// WriteFileAtomic writes data to path atomically and with exactly perm,
// replacing any existing file. It refuses to write through a symlink, and
// installs a fresh file via a same-dir temp + rename — so a crash mid-write
// never truncates the target (the reader sees either the old or the new
// complete file, never an empty/partial one), and a pre-existing loose-mode
// file is replaced by one at perm rather than left group/world-readable
// (#117, #118).
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to write %s through a symlink", path)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	// Best-effort cleanup; a no-op once the rename below has consumed the temp.
	defer func() { _ = os.Remove(tmpName) }()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// WithLock runs fn while holding an exclusive advisory lock on the config
// directory, serializing the whole read-modify-write across concurrent
// `amalit` processes (AI agents shell out in parallel). The OS releases the
// lock when the process exits, so a crash never leaves a stale lock. The lock
// file is separate from the data files it guards.
//
// The wait is bounded by LockWait: past it fn does not run, and the error
// (exit 5) names the lock file, so the person can see what holds it.
func WithLock(fn func() error) error {
	dir, err := EnsureDir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, ".lock")
	lock := flock.New(path)
	ctx, cancel := context.WithTimeout(context.Background(), LockWait)
	defer cancel()
	ok, err := lock.TryLockContext(ctx, 25*time.Millisecond)
	if err != nil && ctx.Err() == nil {
		return err // the lock file itself could not be opened or locked
	}
	if !ok {
		return exitcode.Newf(exitcode.Conflict, "%w: another amalit process has held the config lock %s for more than %s (a keychain unlock prompt, a stopped process?); finish or stop it and try again", ErrLockTimeout, path, LockWait.Round(time.Second))
	}
	defer func() { _ = lock.Unlock() }()
	return fn()
}
