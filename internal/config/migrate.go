package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
)

// Moved is one directory MigrateFromLegacy copied: hadron's (From) to
// amalit's (To).
type Moved struct {
	What     string // "configuration and sign-in" or "state"
	From, To string
	// Skipped are the entries inside From that were not copied, for the
	// caller to name: symlinks (the CLI creates none, cli#2813) and entries
	// this user cannot read.
	Skipped []Skipped
}

// Skipped is one entry of hadron's directory the copy left out.
type Skipped struct {
	Path   string // relative to Moved.From
	Reason string // "a symlink" or "unreadable"
}

// MigrateFromLegacy copies hadron's config and state directories to amalit's
// the first time amalit runs on a machine (hadron-cli#4130), so a user keeps
// their settings, their file-stored sign-in and the state of the hosts they
// run. It runs before any command, every time, and is a no-op once amalit's
// directory exists, or when hadron never had one.
//
// It copies and never moves: hadron's directory is left as it was, so a
// hadron process still running (a host poller started before the upgrade)
// keeps its files, and going back to hadron loses nothing. A copy is made
// whole in a temporary sibling and renamed into place, so another amalit
// starting at the same moment either finds the finished directory or makes
// its own copy and loses the rename; no process ever sees half a copy. A
// copy that fails is an error: the caller must not run the command, which
// could otherwise create amalit's directory empty and leave the old settings
// behind for good.
//
// The OS keychain is migrated separately, a token at a time (auth/store).
func MigrateFromLegacy() ([]Moved, error) {
	var moved []Moved
	for _, d := range []struct {
		what      string
		cur, prev func() (string, error)
	}{
		{"configuration and sign-in", Dir, LegacyDir},
		{"state", StateDir, LegacyStateDir},
	} {
		to, err := d.cur()
		if err != nil {
			return moved, err
		}
		from, err := d.prev()
		if err != nil {
			return moved, err
		}
		done, skipped, err := copyDirOnce(from, to)
		if err != nil {
			return moved, fmt.Errorf("copying hadron's %s from %s to %s: %w", d.what, from, to, err)
		}
		if done {
			moved = append(moved, Moved{What: d.what, From: from, To: to, Skipped: skipped})
		}
	}
	return moved, nil
}

// copyDirOnce copies the directory from to to unless to exists (as anything)
// or from does not. It reports whether this call made the copy, and what it
// left out.
func copyDirOnce(from, to string) (bool, []Skipped, error) {
	if _, err := os.Lstat(to); err == nil {
		return false, nil, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, nil, err
	}
	fi, err := os.Stat(from) // a symlinked ~/.config/hadron (dotfiles) is followed
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	if !fi.IsDir() {
		return false, nil, fmt.Errorf("%s is not a directory", from)
	}
	parent := filepath.Dir(to)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return false, nil, err
	}
	// One first run copies at a time. A run killed mid-copy leaves its
	// temporary directory, credential files and all, and the only run that may
	// remove it is one that holds this lock: a live copy holds it too, so a
	// directory seen under the lock is stale, never one being filled (#4143).
	release, err := lockMigrate(parent)
	if err != nil {
		return false, nil, err
	}
	defer release()
	if _, err := os.Lstat(to); err == nil {
		return false, nil, nil // another amalit finished the copy while this one waited
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, nil, err
	}
	stale, _ := filepath.Glob(filepath.Join(parent, "."+Name+"-migrate-*"))
	for _, d := range stale {
		_ = os.RemoveAll(d)
	}
	tmp, err := makeMigrateTemp(parent)
	if err != nil {
		return false, nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(tmp)
		}
	}()
	// filepath.WalkDir does not descend into a symlinked root: walk the
	// directory the link names, or the copy comes out empty.
	src, err := filepath.EvalSymlinks(from)
	if err != nil {
		return false, nil, err
	}
	skipped, err := copyTree(src, tmp)
	if err != nil {
		return false, nil, err
	}
	if err := os.Chmod(tmp, fi.Mode().Perm()); err != nil {
		return false, nil, err
	}
	if err := os.Rename(tmp, to); err != nil {
		if _, serr := os.Lstat(to); serr == nil {
			return false, nil, nil // another amalit finished the copy first
		}
		return false, nil, err
	}
	keep = true
	return true, skipped, nil
}

// copyTree copies the contents of src into the existing directory dst:
// directories and regular files. A file keeps its permission bits exactly; a
// directory keeps them with owner rwx added, so the copy can fill it.
//
// Left out, and returned relative to src for the caller to name: a symlink,
// neither followed nor recreated (the CLI creates no symlinks, cli#2813), and
// an entry this user may not read (a root-owned file left by `sudo hadron`):
// failing on it would stop every command, with nothing the user could do but
// fix permissions. Left out silently: an entry that is gone by the time it is
// read (a hadron process still running removes its own lock and temporary
// files), and sockets, pipes and devices, which are a running process's, not
// settings. Any other error fails the copy.
func copyTree(src, dst string) ([]Skipped, error) {
	skipped := []Skipped{}
	skip := func(path, reason string) {
		rel, err := filepath.Rel(src, path)
		if err != nil {
			rel = path
		}
		skipped = append(skipped, Skipped{Path: rel, Reason: reason})
	}
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return nil
			case errors.Is(err, fs.ErrPermission) && path != src:
				skip(path, "unreadable")
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		switch mode := info.Mode(); {
		case mode.IsDir():
			return os.Mkdir(target, mode.Perm()|0o700)
		case mode&fs.ModeSymlink != 0:
			skip(path, "a symlink")
			return nil
		case mode.IsRegular():
			in, err := os.Open(path) // #nosec G304 -- a file under hadron's own config or state directory
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return nil
			case errors.Is(err, fs.ErrPermission):
				skip(path, "unreadable")
				return nil
			case err != nil:
				return err
			}
			defer func() { _ = in.Close() }()
			return copyFile(in, target, mode.Perm())
		default:
			return nil
		}
	})
	return skipped, err
}

func copyFile(in io.Reader, dst string, perm fs.FileMode) (err error) {
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm) // #nosec G304 -- under the migration's own temporary directory
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		return err
	}
	return out.Chmod(perm) // the umask may have narrowed the create mode; keep the source's bits exactly
}

// lockMigrate takes the first-run copy lock for the directory parent: a file in
// parent, apart from the directories it guards. The OS releases it when the
// process exits, so a killed run never leaves it held.
func lockMigrate(parent string) (release func(), err error) {
	l := flock.New(filepath.Join(parent, "."+Name+"-migrate.lock"))
	if err := l.Lock(); err != nil {
		return nil, err
	}
	return func() { _ = l.Unlock() }, nil
}

// makeMigrateTemp makes the temporary directory the copy is built in, 0700
// whatever the umask: credential files sit in it until it is renamed into place.
func makeMigrateTemp(parent string) (string, error) {
	tmp, err := os.MkdirTemp(parent, "."+Name+"-migrate-*")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o700); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	return tmp, nil
}
