// Package filterreport implements the read-only, operator-run filter report.
// It has no process-control, prompt-delivery or persistence capability.
package filterreport

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/bindingcache"
)

// cacheReader reads a binding file: owner, type and mode are judged from the opened file (cli#4771).
var cacheReader bindingcache.Reader

// ErrBindingNotTrusted is the fixed, path-free code for a binding that was found and not believed (a link, a FIFO, another
// owner, a loose mode, oversize): reported as such, never as "unreadable" or no binding.
var ErrBindingNotTrusted = errors.New("binding_not_trusted")

// ErrParentPlainBoundary is ReadNearestBinding's answer when the nearest metadata is an enclosing directory's plain cache: it is a
// boundary (the walk does not fall through to another worker) and is not read, so the caller can say to run from the worker's own
// directory instead of "no binding".
var ErrParentPlainBoundary = errors.New("binding_parent_plain_not_read")

// Binding is the local identity used only to join a terminal to the team roster.
type Binding struct {
	WorkerID string `json:"workerId"`
	AppID    string `json:"appId"`
	Server   string `json:"server"`
}

func smallFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("unreadable_file")
	}
	f, err := openRead(path)
	if err != nil {
		return nil, errors.New("unreadable_file")
	}
	defer func() { _ = f.Close() }()
	if info, e := f.Stat(); e != nil || !info.Mode().IsRegular() {
		return nil, errors.New("unreadable_file")
	}
	b, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(b) > 65536 {
		return nil, errors.New("unreadable_file")
	}
	return b, nil
}

// ReadBinding reads the git pointer itself; it never invokes git or creates a cache.
func ReadBinding(worktree string) (Binding, error) {
	var b Binding
	home := filepath.Join(worktree, ".git")
	plain := false
	info, err := os.Lstat(home)
	switch {
	case os.IsNotExist(err):
		home = filepath.Join(worktree, bindingcache.PlainDirName)
		plain = true
	case err != nil:
		return b, errors.New("binding_unreadable")
	case info.IsDir():
	case info.Mode().IsRegular():
		// A .git that is a regular file is the pointer. One that is a FIFO or a link falls to the default below and reads as
		// "unreadable", not "not trusted": it is the pointer, not a binding, so no trust is judged there and it is never waited
		// on (smallFile and the default never open a FIFO blocking); failing closed is the same either way.
		data, e := smallFile(home)
		if e != nil || !strings.HasPrefix(string(data), "gitdir: ") {
			return b, errors.New("binding_unreadable")
		}
		home = strings.TrimSpace(strings.TrimPrefix(string(data), "gitdir: "))
		if !filepath.IsAbs(home) {
			home = filepath.Join(worktree, home)
		}
	default:
		return b, errors.New("binding_unreadable")
	}
	var data []byte
	if plain {
		data, err = cacheReader.ReadPlain(home, bindingcache.FileName, true, 65536)
	} else {
		data, err = cacheReader.ReadGitFile(filepath.Join(home, bindingcache.FileName), 65536)
	}
	if err != nil {
		if _, refused := bindingcache.IsUntrusted(err); refused {
			return Binding{}, ErrBindingNotTrusted
		}
		return Binding{}, errors.New("binding_unreadable")
	}
	if json.Unmarshal(data, &b) != nil || b.WorkerID == "" {
		return Binding{}, errors.New("binding_unreadable")
	}
	return b, nil
}

// ReadNearestBinding resolves the ambient binding from inside a worktree, without
// git. The first metadata boundary wins; an unreadable nested binding never
// falls through to a different, enclosing worker. A plain directory's cache is the
// binding of that directory only, so it is read where the walk starts and never adopted
// from a parent: a cache planted in an enclosing directory is no worker's ambient binding.
func ReadNearestBinding(path string) (Binding, error) {
	start := true
	for {
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil || !os.IsNotExist(err) {
			return ReadBinding(path)
		}
		if _, err := os.Lstat(filepath.Join(path, bindingcache.PlainDirName)); err == nil || !os.IsNotExist(err) {
			if start {
				return ReadBinding(path)
			}
			// A boundary, so the walk never falls through to an enclosing worker, but not read: it is not this directory's binding.
			return Binding{}, ErrParentPlainBoundary
		}
		start = false
		parent := filepath.Dir(path)
		if parent == path {
			return Binding{}, errors.New("binding_unreadable")
		}
		path = parent
	}
}
