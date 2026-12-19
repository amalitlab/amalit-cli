package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Moved is one directory MigrateFromLegacy copied: hadron's (From) to
// amalit's (To).
type Moved struct {
	What     string // "configuration and sign-in" or "state"
	From, To string
	// Links are the symlinks inside From that were not copied, relative to
	// From. The CLI creates no symlinks (cli#2813), so the user re-creates
	// them by hand; the caller names each.
	Links []string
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
		done, links, err := copyDirOnce(from, to)
		if err != nil {
			return moved, fmt.Errorf("copying hadron's %s from %s to %s: %w", d.what, from, to, err)
		}
		if done {
			moved = append(moved, Moved{What: d.what, From: from, To: to, Links: links})
		}
	}
	return moved, nil
}

// copyDirOnce copies the directory from to to unless to exists (as anything)
// or from does not. It reports whether this call made the copy, and the
// symlinks it left out.
func copyDirOnce(from, to string) (bool, []string, error) {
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
	tmp, err := os.MkdirTemp(parent, "."+Name+"-migrate-*")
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
	links, err := copyTree(src, tmp)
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
	return true, links, nil
}

// copyTree copies the contents of src into the existing directory dst:
// directories and regular files, with their permission bits. A symlink is
// neither followed nor recreated (the CLI creates no symlinks, cli#2813): it
// is returned, relative to src, for the caller to name. Sockets, pipes and
// devices are skipped: they are a running process's, not settings.
func copyTree(src, dst string) ([]string, error) {
	links := []string{}
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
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
		if err != nil {
			return err
		}
		switch mode := info.Mode(); {
		case mode.IsDir():
			return os.Mkdir(target, mode.Perm()|0o700)
		case mode&fs.ModeSymlink != 0:
			links = append(links, rel)
			return nil
		case mode.IsRegular():
			return copyFile(path, target, mode.Perm())
		default:
			return nil
		}
	})
	return links, err
}

func copyFile(src, dst string, perm fs.FileMode) (err error) {
	in, err := os.Open(src) // #nosec G304 -- a file under hadron's own config or state directory
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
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
