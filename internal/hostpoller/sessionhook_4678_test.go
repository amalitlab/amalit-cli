//go:build !windows

package hostpoller

import (
	"os"
	"path/filepath"
	"testing"
)

// cli#4678: UnderDir decides whether a build runs from the temp folder, and a wrong answer either lets a scratch build
// take over a live hook or keeps a real build out. Every case is built under one t.TempDir used as the "temp folder".
func TestUnderDir4678(t *testing.T) {
	tmp := t.TempDir()
	child := filepath.Join(tmp, "a", "amalit")
	sibling := tmp + "x" // /…/001x beside /…/001: a prefix, not a child
	for _, p := range []string{filepath.Dir(child), sibling} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The running build exists, so a link is resolved through it: the child is a real file.
	if err := os.WriteFile(child, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "via-link")
	if err := os.Symlink(tmp, linked); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		p, dir string
		want   bool
	}{
		"the folder itself":                {tmp, tmp, true},
		"a child":                          {child, tmp, true},
		"a child that does not exist":      {filepath.Join(tmp, "gone", "amalit"), tmp, true},
		"a sibling sharing the prefix":     {filepath.Join(sibling, "amalit"), tmp, false},
		"the parent":                       {filepath.Dir(tmp), tmp, false},
		"a path through a link to the dir": {filepath.Join(linked, "a", "amalit"), tmp, true},
		"the folder given as a link":       {child, linked, true},
		"an unrelated path":                {"/usr/bin/amalit", tmp, false},
		"an empty path":                    {"", tmp, false},
		"an empty folder":                  {child, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := UnderDir(c.p, c.dir); got != c.want {
				t.Errorf("UnderDir(%q, %q) = %t, want %t", c.p, c.dir, got, c.want)
			}
		})
	}
}

// A hook for a directory with an executable bit is not a hook for a binary that can be run.
func TestARunnableFileIsARegularExecutable4678(t *testing.T) {
	d := t.TempDir()
	exe := filepath.Join(d, "exe")
	plain := filepath.Join(d, "plain")
	dir := filepath.Join(d, "dir")
	for p, mode := range map[string]os.FileMode{exe: 0o755, plain: 0o644} {
		if err := os.WriteFile(p, []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{exe: true, plain: false, dir: false, filepath.Join(d, "gone"): false} {
		if got := runnableFile(p); got != want {
			t.Errorf("runnableFile(%s) = %t, want %t", filepath.Base(p), got, want)
		}
	}
}
