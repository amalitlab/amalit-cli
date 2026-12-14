//go:build unix

package delivery

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// openExistingLockFile opens the lock file name inside dir for reading, never
// creating it, with openLockFile's link refusals: dir is opened
// O_NOFOLLOW|O_DIRECTORY and the file relative to it, O_NOFOLLOW|O_NONBLOCK. A missing
// file is an error that matches os.ErrNotExist (hadron-cli#3809).
func openExistingLockFile(dir, name string) (*os.File, error) {
	dfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("opening the session binding location%s: %w", lockOpenHint(err), err)
	}
	defer func() { _ = unix.Close(dfd) }()
	// O_NONBLOCK: a FIFO at the lock path must not hang the open before the
	// caller's regular-file check refuses it. It does not affect flock.
	fd, err := unix.Openat(dfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, os.ErrNotExist
	}
	if err != nil {
		return nil, fmt.Errorf("opening the host-move lock%s: %w", lockOpenHint(err), err)
	}
	return os.NewFile(uintptr(fd), filepath.Join(dir, name)), nil
}

// tryLockShared takes a shared flock without waiting: false while another
// descriptor holds the exclusive lock. Closing the file releases it.
func tryLockShared(f *os.File) (bool, error) {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}
