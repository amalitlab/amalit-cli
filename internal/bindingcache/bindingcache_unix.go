//go:build !windows

package bindingcache

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func (r Reader) euid() uint32 {
	if r.UID != nil {
		return uint32(r.UID()) // #nosec G115 — an effective uid is never negative
	}
	return uint32(os.Geteuid()) // #nosec G115 — an effective uid is never negative
}

// CheckPlain judges a plain directory's cache by path, before anything in it is read: the directory and the binding file must
// each be the real thing (not a link, a directory and a regular file), owned by the reader, and, strict, not writable by group
// or others. A path that does not exist is not judged. It is the first look; the read (ReadPlain) judges what it opens.
func (r Reader) CheckPlain(cacheDir string, strict bool) error {
	euid := r.euid()
	for _, p := range []struct {
		path string
		dir  bool
	}{{cacheDir, true}, {filepath.Join(cacheDir, FileName), false}} {
		st, err := os.Lstat(p.path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the session binding cache %s cannot be checked: %w", p.path, err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return untrusted(p.path, KindLink, "is a symbolic link")
		}
		if p.dir && !st.IsDir() {
			return untrusted(p.path, KindNotRegular, "is not a directory")
		}
		if !p.dir && !st.Mode().IsRegular() {
			return untrusted(p.path, KindNotRegular, "is not a regular file")
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !ok {
			return untrusted(p.path, "", "owner cannot be read, so it is not trusted") // fails closed, never open
		}
		if sys.Uid != euid {
			return &Untrusted{Path: p.path, FileUID: int(sys.Uid), ReaderUID: int(euid)}
		}
		if strict && st.Mode().Perm()&0o022 != 0 {
			return untrusted(p.path, KindLooseMode, "can be written by group or others")
		}
	}
	return nil
}

// ReadPlain reads name in a plain directory's cache and judges what it opened, not the path it named: the cache directory and
// then the file are opened without following a link (openat on the descriptor above), and the owner, type and mode are read
// from those descriptors, so a replacement swapped in after CheckPlain's look is the one judged. The file is opened
// non-blocking, so a FIFO swapped in is refused, not waited on, and at most limit bytes are read (a larger file is untrusted).
// strict is the READ judgement; a bind passes false and repairs a mode itself. A file or directory that is not there is
// os.ErrNotExist. The working directory itself is the anchor: a swap of that directory is out of reach of any check made from
// inside it.
func (r Reader) ReadPlain(cacheDir, name string, strict bool, limit int64) ([]byte, error) {
	euid := r.euid()
	pfd, err := unix.Open(filepath.Dir(cacheDir), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT { //nolint:errorlint // unix.Open returns the bare Errno
			return nil, os.ErrNotExist
		}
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
			return untrusted(what, KindNotRegular, "is not a "+map[bool]string{true: "directory", false: "regular file"}[wantDir])
		}
		if st.Uid != euid {
			return &Untrusted{Path: what, FileUID: int(st.Uid), ReaderUID: int(euid)}
		}
		if strict && st.Mode&0o022 != 0 {
			return untrusted(what, KindLooseMode, "can be written by group or others")
		}
		return nil
	}
	dfd, err := unix.Openat(pfd, filepath.Base(cacheDir), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT { //nolint:errorlint // unix.Openat returns the bare Errno
			return nil, os.ErrNotExist
		}
		return nil, openUntrusted(cacheDir, err)
	}
	defer func() { _ = unix.Close(dfd) }()
	if err := judge(dfd, cacheDir, true); err != nil {
		return nil, err
	}
	path := filepath.Join(cacheDir, name)
	ffd, err := unix.Openat(dfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT { //nolint:errorlint // unix.Openat returns the bare Errno
			return nil, os.ErrNotExist
		}
		return nil, openUntrusted(path, err)
	}
	f := os.NewFile(uintptr(ffd), path) // #nosec G115 — a descriptor openat just returned
	defer func() { _ = f.Close() }()
	if err := judge(ffd, path, false); err != nil {
		return nil, err
	}
	return readBounded(f, path, limit)
}

// ReadRegular reads a file of a git dir (the binding, or the .git pointer): opened non-blocking and judged from the descriptor,
// so a FIFO there is refused, not waited on; at most limit bytes (a larger file is untrusted). noFollow refuses a link. The
// git dir is the same user's and git guards it, so this is NOT a security boundary. A missing file is os.ErrNotExist.
func ReadRegular(path string, limit int64, noFollow bool) ([]byte, error) {
	flags := unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC
	if noFollow {
		flags |= unix.O_NOFOLLOW
	}
	fd, err := unix.Open(path, flags, 0)
	if err != nil {
		if err == unix.ENOENT { //nolint:errorlint // unix.Open returns the bare Errno
			return nil, os.ErrNotExist
		}
		if noFollow && err == unix.ELOOP { //nolint:errorlint // the bare Errno
			return nil, untrusted(path, KindLink, "is a symbolic link")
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
		return nil, untrusted(path, KindNotRegular, "is not a regular file")
	}
	return readBounded(f, path, limit)
}

// ReadGitFile reads a file of a worktree's git dir (the session binding) for a reader that ACTS on it or labels with it: opened
// without following a link, non-blocking (a FIFO is refused, not waited on), and judged from the descriptor: a regular file owned
// by the reader and not writable by group or others, at most limit bytes. A missing file is os.ErrNotExist. `session start`
// writes the binding 0600 as the worker's user, so a file that fails this was not written by it.
func (r Reader) ReadGitFile(path string, limit int64) ([]byte, error) {
	euid := r.euid()
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT { //nolint:errorlint // unix.Open returns the bare Errno
			return nil, os.ErrNotExist
		}
		if err == unix.ELOOP { //nolint:errorlint // the bare Errno
			return nil, untrusted(path, KindLink, "is a symbolic link")
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path) // #nosec G115 — a descriptor open just returned
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFREG:
		return nil, untrusted(path, KindNotRegular, "is not a regular file")
	case st.Uid != euid:
		return nil, &Untrusted{Path: path, FileUID: int(st.Uid), ReaderUID: int(euid)}
	case st.Mode&0o022 != 0:
		return nil, untrusted(path, KindLooseMode, "can be written by group or others")
	}
	return readBounded(f, path, limit)
}

func readBounded(f *os.File, path string, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, untrusted(path, KindOversize, fmt.Sprintf("is larger than %d bytes", limit))
	}
	return b, nil
}

// openUntrusted is the refusal of an openat that failed for a reason other than "not there". The words are the ones it has
// always had; the kind is the errno's class: ELOOP and ENOTDIR are what O_NOFOLLOW (with O_DIRECTORY) answers for a link, so
// they stay "link"; any other errno (EACCES, EMFILE, EIO, ...) is "open_failed", which says nothing about a link (cli#4783).
func openUntrusted(path string, err error) error {
	kind := KindOpenFailed
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
		kind = KindLink
	}
	return untrusted(path, kind, "is a symbolic link or cannot be opened: "+err.Error())
}
