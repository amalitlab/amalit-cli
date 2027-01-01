//go:build !windows

package team

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// cacheEuid is os.Geteuid; a test in this package replaces it to stand for "the cache is owned by someone else", which a non-root
// test cannot arrange with chown (cli#4763). Unexported: nothing outside the package, and no built binary's caller, can change
// whose cache is trusted (cli#4765).
//
// The owner is compared with the EFFECTIVE uid. A process that runs as root, or as a service user other than the worker's own,
// therefore refuses a worker user's cache: to it the cache is another user's.
var cacheEuid = os.Geteuid

// checkPlainCacheTrust judges a plain directory's binding cache BEFORE anything in it is believed (cli#4763, conditions of
// #4763). A git worktree's binding lives in the repository's own git dir, which git itself refuses when another user owns it;
// a plain directory has no such guard, so a directory another user owns or can write must never supply an identity (a planted
// .hadron-team/ in a shared directory such as /tmp would otherwise make a command act as the worker it names).
//
// The cache directory and the binding file in it must each be the real thing (not a symbolic link), owned by the caller, and,
// when strict, not writable by group or others. strict is the READ judgement: a bind (strict false) goes on to tighten the
// directory's mode itself (secureCacheDir), so a mode it can repair is not a refusal there, but a link or another owner always
// is. A path that does not exist is not judged: there is nothing to trust yet.
func checkPlainCacheTrust(dir string, strict bool) error {
	euid := uint32(cacheEuid()) // #nosec G115 — an effective uid is never negative
	for _, p := range []struct {
		path string
		dir  bool
	}{{dir, true}, {dir + string(os.PathSeparator) + bindingFileName, false}} {
		st, err := os.Lstat(p.path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the session binding cache %s cannot be checked: %w", p.path, err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link", p.path)
		}
		if p.dir && !st.IsDir() {
			return fmt.Errorf("%s is not a directory", p.path)
		}
		if !p.dir && !st.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p.path)
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("%s: its owner cannot be read, so it is not trusted", p.path) // fails closed, never open
		}
		if sys.Uid != euid {
			return fmt.Errorf("%s is owned by another user", p.path)
		}
		if strict && st.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s can be written by group or others", p.path)
		}
	}
	return nil
}

// readTrustedPlainBinding reads a plain directory's binding file and judges what it opened, not the path it named: the cache
// directory and then the file are opened without following a link (openat on the descriptor above), and the owner, type and mode
// are read from those descriptors (strict: as for a read; a bind passes false and repairs a mode itself), so a replacement swapped in after checkPlainCacheTrust's look is the one judged (cli#4763
// reviews). The working directory itself is the anchor, as for secureCacheDir; a swap of that directory is out of reach of any
// check made from inside it. A file that is not there is os.ErrNotExist, as for a plain read.
func readTrustedPlainBinding(dir string, strict bool) ([]byte, error) {
	euid := uint32(cacheEuid()) // #nosec G115 — an effective uid is never negative
	pfd, err := unix.Open(filepath.Dir(dir), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(pfd) }()
	judge := func(fd int, what string, wantDir bool) error {
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return err
		}
		isDir := st.Mode&unix.S_IFMT == unix.S_IFDIR
		if isDir != wantDir || (!wantDir && st.Mode&unix.S_IFMT != unix.S_IFREG) {
			return fmt.Errorf("%s is not a regular %s", what, map[bool]string{true: "directory", false: "file"}[wantDir])
		}
		if st.Uid != euid {
			return fmt.Errorf("%s is owned by another user", what)
		}
		if strict && st.Mode&0o022 != 0 {
			return fmt.Errorf("%s can be written by group or others", what)
		}
		return nil
	}
	dfd, err := unix.Openat(pfd, filepath.Base(dir), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT { //nolint:errorlint // unix.Openat returns the bare Errno
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("%s is a symbolic link or cannot be opened: %w", dir, err)
	}
	defer func() { _ = unix.Close(dfd) }()
	if err := judge(dfd, dir, true); err != nil {
		return nil, err
	}
	ffd, err := unix.Openat(dfd, bindingFileName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT { //nolint:errorlint // unix.Openat returns the bare Errno
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("%s is a symbolic link or cannot be opened: %w", filepath.Join(dir, bindingFileName), err)
	}
	f := os.NewFile(uintptr(ffd), filepath.Join(dir, bindingFileName)) // #nosec G115 — a descriptor openat just returned
	defer func() { _ = f.Close() }()
	if err := judge(ffd, filepath.Join(dir, bindingFileName), false); err != nil {
		return nil, err
	}
	return io.ReadAll(f)
}

// readBindingRegular reads a worktree's binding file, and refuses, rather than waits on, anything that is not a regular file: it
// is opened O_NONBLOCK and judged from the descriptor, so a FIFO at the binding path of the git dir cannot hang a command (cli#4769).
// This is NOT a security boundary: the git dir is the same user's and git guards it. A link is followed and a missing file is
// os.ErrNotExist, as os.ReadFile did.
func readBindingRegular(path string) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT { //nolint:errorlint // unix.Open returns the bare Errno
			return nil, os.ErrNotExist
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path) // #nosec G115 — a descriptor open just returned
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return io.ReadAll(f)
}
