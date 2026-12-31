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
	// A folder named "..x" is a child, not the parent: the check is on ".." and the separator, not on a ".." prefix.
	dotted := filepath.Join(tmp, "..x", "amalit")
	if err := os.MkdirAll(filepath.Dir(dotted), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dotted, []byte("x"), 0o755); err != nil {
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
		"a sibling sharing the prefix":     {filepath.Join(sibling, "amalit"), tmp, false},
		"the parent":                       {filepath.Dir(tmp), tmp, false},
		"a path through a link to the dir": {filepath.Join(linked, "a", "amalit"), tmp, true},
		"the folder given as a link":       {child, linked, true},
		"an unrelated path":                {"/usr/bin/amalit", tmp, false},
		"a child folder named ..x":         {dotted, tmp, true},
		"a relative path, absolute folder": {"amalit", tmp, false},
		"a relative path, relative folder": {"a/amalit", "a", true},
		"an empty path":                    {"", tmp, false},
		"an empty folder":                  {child, "", false},
		"both empty":                       {"", "", false},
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
	owner := filepath.Join(d, "owner-only")
	other := filepath.Join(d, "other-exec-only") // any executable bit counts, whoever it is for
	link := filepath.Join(d, "link")
	broken := filepath.Join(d, "broken")
	for p, mode := range map[string]os.FileMode{exe: 0o755, plain: 0o644, owner: 0o700, other: 0o601} {
		if err := os.WriteFile(p, []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil { // the umask must not trim the mode under test
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(d, "gone"), broken); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{exe: true, owner: true, other: true, link: true, plain: false, dir: false, broken: false, filepath.Join(d, "gone"): false} {
		if got := runnableFile(p); got != want {
			t.Errorf("runnableFile(%s) = %t, want %t", filepath.Base(p), got, want)
		}
	}
}
