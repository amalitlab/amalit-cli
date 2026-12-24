// Package repoconfig finds the per-repo config file the CLI shares with
// hadron-client (cli#4209). The folder is .amalit/; .hadron/ is read as the
// fallback so every existing repo keeps working.
//
// The rule, per directory level: .amalit/config.json first, then
// .hadron/config.json; the nearest level that has either wins; at one level
// .amalit/ wins whole-file, nothing is merged. A file that exists and cannot be
// parsed is the caller's to report: the search does not go on to the other
// folder past it. A file that exists but cannot be read at all is walked past
// (to the other folder, then to the parents) and never adopted; a file shadowed
// by the one that answers, readable or not, is still reported by chat as "also
// present".
package repoconfig

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// Dir is the folder new repos get.
	Dir = ".amalit"
	// LegacyDir is the folder read as the fallback, and still written when it
	// is the one that holds the config.
	LegacyDir = ".hadron"
	// File is the config file's name in either folder.
	File = "config.json"
)

// folders is the lookup order within one directory level. Unexported so no
// caller can reorder it and change which folder wins.
var folders = [...]string{Dir, LegacyDir}

// Candidate is one config.json that exists at a directory level.
type Candidate struct {
	Path string
	// Raw is the file's bytes; nil when ReadErr is set.
	Raw []byte
	// ReadErr is why an existing file could not be read (permissions, a
	// directory in its place). Never fs.ErrNotExist: an absent file is not a
	// candidate.
	ReadErr error
}

// Level lists the config files that exist in dir, in lookup order: .amalit/
// first, then .hadron/.
func Level(dir string) []Candidate {
	var out []Candidate
	for _, folder := range folders {
		path := filepath.Join(dir, folder, File)
		raw, err := os.ReadFile(path)
		switch {
		case err == nil:
			out = append(out, Candidate{Path: path, Raw: raw})
		case !errors.Is(err, fs.ErrNotExist):
			out = append(out, Candidate{Path: path, ReadErr: err})
		}
	}
	return out
}

// Walk visits dir and then each parent up to the filesystem root, calling visit
// with the candidates of every level that has any, nearest first. It stops when
// visit returns true.
func Walk(dir string, visit func(level []Candidate) (stop bool)) {
	for {
		if level := Level(dir); len(level) > 0 && visit(level) {
			return
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return
		}
		dir = parent
	}
}

// NewPath is where a config is created when the walk found none: .amalit/
// in dir.
func NewPath(dir string) string { return filepath.Join(dir, Dir, File) }
