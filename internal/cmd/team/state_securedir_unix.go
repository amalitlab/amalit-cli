//go:build !windows

package team

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// openatCache is unix.Openat; a test replaces it to make the open fail the way
// an interrupted system call does (hadron-cli#3898).
var openatCache = unix.Openat

// secureCacheDir makes the plain directory's cache owner-only through a
// handle opened WITHOUT following a symlink, and returns an os.Root on that
// same directory (proved by file identity) for every later access. A symlink
// swapped in at any moment is refused, never chmodded or followed: the mode
// change lands on exactly the directory opened, and the root is that
// directory whatever happens to the path afterwards (Jibril's BLIND P2 and
// delta on #2229).
//
// The cache is opened by name relative to cwd, a handle on the working
// directory itself, never by its path: a directory created at the working
// directory's old path cannot receive it (hadron-cli#3876). os.Root follows a
// symlink that stays inside the root even with O_NOFOLLOW, so the no-follow
// open is an openat on cwd's descriptor. display names the cache in errors.
func secureCacheDir(cwd *os.File, cwdRoot *os.Root, name, display string) (*os.Root, error) {
	var fd int
	var err error
	for { // os.OpenFile retries an interrupted open; the raw call must too (#3898 F4)
		fd, err = openatCache(int(cwd.Fd()), name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
		if err != unix.EINTR { //nolint:errorlint // unix.Openat returns the bare Errno
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("the session binding cache %s must be a real directory (not a symbolic link): %w", display, err)
	}
	f := os.NewFile(uintptr(fd), display) // #nosec G115 — a descriptor openat just returned
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o700); err != nil {
		return nil, err
	}
	root, err := cwdRoot.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if rs, serr := root.Stat("."); serr != nil || !os.SameFile(opened, rs) {
		_ = root.Close()
		return nil, fmt.Errorf("the session binding cache %s changed while it was being secured: nothing was changed", display)
	}
	return root, nil
}
