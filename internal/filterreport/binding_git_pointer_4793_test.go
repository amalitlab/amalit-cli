//go:build !windows

package filterreport

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A .git that is a FIFO or a link is the git pointer, not a binding (cli#4793); its tests use the helpers of the trusted-reader
// tests (within4771, write).

// A .git that is a FIFO or a link is the pointer, not a binding: the read never waits on it, and reads "unreadable" (no trust is
// judged there), where a binding file that is a FIFO or a link is "not trusted".
func TestReadBindingNeverWaitsOnAFifoOrLinkGitPointer4793(t *testing.T) {
	for name, mk := range map[string]func(t *testing.T, p string){
		"FIFO": func(t *testing.T, p string) {
			if err := syscall.Mkfifo(p, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"link": func(t *testing.T, p string) {
			target := filepath.Join(t.TempDir(), "target")
			write(t, target, "gitdir: /nowhere\n")
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
		},
	} {
		tree := t.TempDir()
		mk(t, filepath.Join(tree, ".git"))
		within4771(t, func() {
			_, err := ReadBinding(tree)
			if err == nil || errors.Is(err, ErrBindingNotTrusted) || err.Error() != "binding_unreadable" {
				t.Errorf("%s .git: want binding_unreadable, never waited and never not-trusted, got %v", name, err)
			}
		})
	}
}
