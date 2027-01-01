//go:build !windows

package delivery

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// closedCodes4795 is the closed set of codes a refused binding may carry (internal/bindingcache's kinds, and the two of this
// package): a code is a member of it, never a string that merely lacks some characters.
var closedCodes4795 = map[string]bool{
	"foreign_owner": true, "loose_mode": true, "link": true, "not_regular": true, "oversize": true, "open_failed": true,
	"untrusted": true, codeNotABinding: true, codeUnreadable: true,
}

// mkfifoOrSkip4795 makes a FIFO, and skips only where the host cannot (ENOSYS, EPERM): any other failure of mkfifo is a failure of
// the test, not a reason to drop the row (cli#4795 item 4).
func mkfifoOrSkip4795(t *testing.T, path string) {
	t.Helper()
	err := mkfifo4789(path)
	if errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.EPERM) {
		t.Skipf("this host cannot make a FIFO: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func gitDirWith4795(t *testing.T) (worktree, binding string) {
	t.Helper()
	worktree = t.TempDir()
	if err := os.Mkdir(filepath.Join(worktree, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	return worktree, filepath.Join(worktree, ".git", bindingFileName)
}

// cli#4795 item 4: the git-dir rows the plain reader already had (a link, a FIFO), the fixed code of a read that fails and is not
// an *Untrusted ("unreadable", through readBindingIDs itself), and the code coming through with its own why.
func TestGitDirBindingCodes4795(t *testing.T) {
	t.Run("a link is link", func(t *testing.T) {
		wt, f := gitDirWith4795(t)
		if err := os.Symlink(filepath.Join(wt, "elsewhere"), f); err != nil {
			t.Fatal(err)
		}
		if b := WorktreeBinding(wt); !b.Unusable || b.Code != "link" {
			t.Errorf("want unusable with code link, got %+v", b)
		}
	})
	t.Run("a FIFO is not_regular", func(t *testing.T) {
		wt, f := gitDirWith4795(t)
		mkfifoOrSkip4795(t, f)
		if b := WorktreeBinding(wt); !b.Unusable || b.Code != "not_regular" {
			t.Errorf("want unusable with code not_regular, got %+v", b)
		}
	})
	t.Run("an open that fails and is no *Untrusted is unreadable", func(t *testing.T) {
		// A name longer than NAME_MAX fails to open for every user, root too (ENAMETOOLONG): the git-dir reader answers a plain
		// *os.PathError, so the code is refusalCode's fallback.
		st := readBindingIDs(filepath.Join(t.TempDir(), strings.Repeat("a", 300), bindingFileName))
		if st.Worker != unusableBinding || st.Code != codeUnreadable {
			t.Errorf("want an unusable binding with code %q, got %+v", codeUnreadable, st)
		}
		if st.Why == "" || st.Why == st.Code {
			t.Errorf("the free text stays, and is not the code: %+v", st)
		}
	})
}

// cli#4795 item 5: the state keeps the free text and the code in their own fields; a struct that swapped them (or returned the
// code as the text) fails here.
func TestBindingStateKeepsWhyAndCodeApart4795(t *testing.T) {
	_, f := gitDirWith4795(t)
	if err := os.WriteFile(f, []byte(goodBinding4771), 0o600); err != nil { // #nosec G306 -- a fixture
		t.Fatal(err)
	}
	// 0o666 on purpose: the row is a file any user can write, which the reader must refuse.
	if err := os.Chmod(f, 0o666); err != nil { // #nosec G302 -- the loose mode is the fixture
		t.Fatal(err)
	}
	st := readBindingIDs(f)
	if st.Worker != unusableBinding || st.Session != "" {
		t.Fatalf("a loose binding is unusable: %+v", st)
	}
	if st.Code != "loose_mode" {
		t.Errorf("Code %q, want loose_mode", st.Code)
	}
	if !strings.Contains(st.Why, f) || strings.Contains(st.Why, "loose_mode") {
		t.Errorf("Why %q is the operator's text naming the file, not the code", st.Why)
	}
	// A usable one carries the ids and no why or code.
	if err := os.Chmod(f, 0o600); err != nil {
		t.Fatal(err)
	}
	if st := readBindingIDs(f); st.Worker == unusableBinding || st.Worker == "" || st.Why != "" || st.Code != "" {
		t.Errorf("a trusted binding: %+v", st)
	}
}
