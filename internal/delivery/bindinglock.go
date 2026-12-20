package delivery

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// bindingLockFileName is the lock `amalit team session start` (and every other
// binding writer) holds while it changes a worktree's binding: the same file
// internal/cmd/team locks, beside the binding, never the binding itself (a
// rename would replace the locked inode).
const bindingLockFileName = "hadron-team-session.lock"

// lockOpenHook runs between LockBinding's directory check and its open; a test
// uses it to swap the directory the way a worker could.
var lockOpenHook func(dir string)

// ErrBindingLockBusy: the binding's writer held the lock for the whole wait.
var ErrBindingLockBusy = errors.New("the worktree's session binding is being written")

// LockBinding takes the worktree's session-binding lock, waiting at most wait
// for a writer to finish. The caller holds it from its final binding read
// through its action: the stop path releases after each signal syscall,
// before grace waits (it is Linux-only; a host without /proc and pidfd errors
// out and never signals). A binding writer waits until this authority is
// released. The kernel drops the lock when the descriptor closes, including
// on process death.
//
// A path that is not a worktree or a plain directory at all has no binding
// location and nothing to lock: the release is a no-op and the error nil.
// On Unix, a missing plain-directory cache or a missing lock in either
// binding location is created only as the worktree owner's uid. Existing
// locks are opened under normal OS permissions. An unreadable .git pointer
// is an error: nothing can be said about who writes there.
func LockBinding(worktree string, wait time.Duration) (release func(), err error) {
	return lockInBindingDir(worktree, bindingLockFileName, wait)
}

// RemoveBinding removes worktree's session binding while it still names
// workerID and sessionID, under the binding lock. No binding is no error.
func RemoveBinding(worktree, workerID, sessionID string) error {
	release, err := LockBinding(worktree, 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	worker, session := boundIDs(worktree)
	if worker == "" && session == "" {
		return nil
	}
	if worker != workerID || session != sessionID {
		return errors.New("the worktree's session binding names another worker or session, so it was left")
	}
	return os.Remove(BindingPath(worktree))
}

// BindingPath is the file that holds worktree's session binding.
func BindingPath(worktree string) string {
	dir, state := bindingDir(worktree)
	if state == bindingDirPlain {
		dir = filepath.Join(worktree, plainCacheName)
	}
	return filepath.Join(dir, bindingFileName)
}

// moveLockFileName is held by one `team host move` target run over a worktree
// from its binding read until the agent it launched has bound. It is not the
// binding lock: that agent takes the binding lock to write the binding.
const moveLockFileName = "hadron-host-move.lock"

// ErrMoveLockBusy: another move run holds the worktree.
var ErrMoveLockBusy = errors.New("another `team host move` is launching in this worktree")

// moveLockWait is how long LockMove retries a held lock before refusing,
// whoever holds it (hadron-cli#3809). MoveLockHeld holds it (shared) only for
// the instant of its test, so a move that meets the probe waits it out instead
// of being refused as if another move ran. Against another move run, which
// holds the lock for minutes, it is refused after the wait, or takes the lock
// if that run released it within the wait (the same as starting after it).
var moveLockWait = 2 * time.Second

// LockMove takes the worktree's host-move lock, retrying for at most
// moveLockWait: long enough to outlast a MoveLockHeld probe; a move run still
// holding the lock after it is refused with ErrMoveLockBusy.
func LockMove(worktree string) (release func(), err error) {
	release, err = lockInBindingDir(worktree, moveLockFileName, moveLockWait)
	if errors.Is(err, ErrBindingLockBusy) {
		return nil, ErrMoveLockBusy
	}
	return release, err
}

// lockBusyHook, when set, runs each time a lock attempt finds the lock held;
// a test waits on it to know a taker really met the holder.
var lockBusyHook func(name string)

// moveProbeHook runs while MoveLockHeld holds its shared test lock; a test
// starts a LockMove there.
var moveProbeHook func()

// MoveLockHeld reports whether a `team host move` run holds the worktree's
// host-move lock (hadron-cli#3809). Held means the kernel lock: the lock file
// stays on disk after every move, so a file nobody locks is not held. The
// test creates nothing (a missing location or file is simply not held) and
// keeps nothing: it takes a shared lock without waiting and drops it at once.
// That instant is the only time it can collide with a move, which LockMove
// waits out (moveLockWait). A worktree with no binding location has no
// move lock. An unusable location is an error, so the caller fails closed.
func MoveLockHeld(worktree string) (bool, error) {
	dir, state := bindingDir(worktree)
	switch state {
	case bindingDirNone:
		return false, nil
	case bindingDirUnusable:
		return false, errors.New("the worktree's .git pointer cannot be read")
	case bindingDirPlain:
		dir = filepath.Join(worktree, plainCacheName)
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) && state == bindingDirPlain {
		return false, nil // no cache yet: no move has locked here
	}
	if err != nil {
		// Report the failure as itself (permission, I/O, gone): it is not a
		// not-a-directory refusal (hadron-cli#3827 F2).
		return false, fmt.Errorf("the host-move lock was not read because checking the session binding location failed: %w", err)
	}
	if !info.IsDir() {
		return false, errors.New("the session binding location is not a plain directory (a link or a file?), so the host-move lock was not read")
	}
	f, err := openExistingLockFile(dir, moveLockFileName)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }() // closing drops the shared lock
	if info, err := f.Stat(); err != nil {
		return false, fmt.Errorf("reading the host-move lock's file type: %w", err)
	} else if !info.Mode().IsRegular() {
		return false, errors.New("the host-move lock is not a regular file, so it was not read")
	}
	ok, err := tryLockShared(f)
	if err != nil {
		return false, fmt.Errorf("reading the host-move lock: %w", err)
	}
	if ok && moveProbeHook != nil {
		moveProbeHook()
	}
	return !ok, nil
}

func lockInBindingDir(worktree, name string, wait time.Duration) (release func(), err error) {
	dir, state := bindingDir(worktree)
	var beforeCreate func() error
	switch state {
	case bindingDirNone:
		return func() {}, nil
	case bindingDirUnusable:
		return nil, errors.New("the worktree's .git pointer cannot be read")
	case bindingDirGit, bindingDirPlain:
		beforeCreate = func() error { return allowBindingCreation(worktree) }
		if state == bindingDirGit {
			break
		}
		// A plain directory's cache is created by the first bind, under this
		// same lock. Create it here, owner-only, as that bind does, so the
		// lock exists for both sides before anyone reads or writes: a bind
		// that races the stop then waits on this lock instead of slipping by.
		// The tree is writable by the worker, so nothing here follows a link:
		// the cache is made with Mkdir (never MkdirAll) and must be a real
		// directory afterwards.
		dir = filepath.Join(worktree, plainCacheName)
		if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
			if err := beforeCreate(); err != nil {
				return nil, err
			}
			if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, fmt.Errorf("creating the session binding cache: %w", err)
			}
		}
	}
	// Whatever holds the lock must be a real directory, never a link into
	// somewhere the poller should not create files.
	info, err := os.Lstat(dir)
	if err != nil {
		// Report the failure as itself (permission, I/O, gone): it is not a
		// not-a-directory refusal (hadron-cli#3837, as the probe since #3827).
		return nil, fmt.Errorf("the session binding lock was not taken because checking the session binding location failed: %w", err)
	}
	if !info.IsDir() {
		return nil, errors.New("the session binding location is not a plain directory (a link or a file?), so it was not locked")
	}
	// The directory was checked above for a clear refusal; the open below does
	// not trust that check (a worker can swap the directory for a link in
	// between): it opens the directory and then the file relative to it,
	// refusing links, so the file is created only where it was validated.
	if lockOpenHook != nil {
		lockOpenHook(dir)
	}
	f, err := openLockFile(dir, name, beforeCreate)
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("the session binding lock is not a regular file, so it was not taken")
	}
	deadline := time.Now().Add(wait)
	for {
		ok, lerr := tryLockReporter(f)
		if lerr != nil {
			_ = f.Close()
			return nil, fmt.Errorf("taking the session binding lock: %w", lerr)
		}
		if ok {
			return func() { _ = f.Close() }, nil // closing releases it
		}
		if lockBusyHook != nil {
			lockBusyHook(name)
		}
		if !time.Now().Before(deadline) {
			_ = f.Close()
			return nil, ErrBindingLockBusy
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// fileAttributeReparsePoint is Windows' FILE_ATTRIBUTE_REPARSE_POINT: a
// symlink, junction or mount point. It lives here, not in the Windows file, so
// the refusal rule is a unit seam every platform's tests can pin.
const fileAttributeReparsePoint = 0x400

// refusesAttributes says whether a Windows handle's file attributes name a
// reparse point, which the lock never uses (hadron-cli#2079).
func refusesAttributes(attrs uint32) error {
	if attrs&fileAttributeReparsePoint != 0 {
		return errors.New("the session binding location is a link, so it was not used")
	}
	return nil
}

// LockUsersHint ends the manual-delete advice in a lock error: the lock file
// may be removed only while every user of the lock stays stopped for the whole
// deletion, since a user that locked the old inode would not exclude one that
// locks a new file (#2327).
const LockUsersHint = "every lock user (the amalit team session commands, amalit task use, chat reads, watermarks and mark-read that check or write the binding, the host poller's stop and relaunch paths, and team host move's stop) stays stopped for the whole deletion"
