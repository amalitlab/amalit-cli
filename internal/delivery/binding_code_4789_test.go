//go:build !windows

package delivery

import (
	"os"
	"path/filepath"
	"testing"
)

// cli#4789: WorktreeBinding names a refused binding by a fixed code that carries no path and no errno, for the reports that leave
// the host (the poller's end and stop reasons go to the server). The free text stays in NotTrusted for the operator's terminal.
func TestWorktreeBindingNamesARefusedBindingByACode4789(t *testing.T) {
	for name, c := range map[string]struct {
		plant func(t *testing.T) string
		code  string
	}{
		"plain: loose mode": {func(t *testing.T) string {
			return plainWith4771(t, bindingFileName, goodBinding4771, 0o700, 0o666)
		}, "loose_mode"},
		"plain: not JSON": {func(t *testing.T) string {
			return plainWith4771(t, bindingFileName, "not json", 0o700, 0o600)
		}, "not_a_binding"},
		"plain: a fifo": {func(t *testing.T) string {
			d := plainWith4771(t, bindingFileName, goodBinding4771, 0o700, 0o600)
			p := filepath.Join(d, plainCacheName, bindingFileName)
			_ = os.Remove(p)
			mkfifoOrSkip4795(t, p)
			return d
		}, "not_regular"},
		"git: not JSON": {func(t *testing.T) string {
			d := t.TempDir()
			if err := os.Mkdir(filepath.Join(d, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(d, ".git", bindingFileName), []byte("not json"), 0o600); err != nil { // #nosec G306 -- a fixture
				t.Fatal(err)
			}
			return d
		}, "not_a_binding"},
		// readBindingIDs (a git dir): the refusal is an *Untrusted from the reader, so its bindingcache code comes through.
		"git: loose mode": {func(t *testing.T) string {
			d := t.TempDir()
			if err := os.Mkdir(filepath.Join(d, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(d, ".git", bindingFileName), []byte(goodBinding4771), 0o600); err != nil { // #nosec G306 -- a fixture
				t.Fatal(err)
			}
			// 0o666 on purpose: the row is a file any user can write, which the reader must refuse (gosec G302 wants 0600 or tighter).
			if err := os.Chmod(filepath.Join(d, ".git", bindingFileName), 0o666); err != nil { // #nosec G302 -- the loose mode is the fixture
				t.Fatal(err)
			}
			return d
		}, "loose_mode"},
		"git: a .git pointer that cannot be read": {func(t *testing.T) string {
			d := t.TempDir()
			if err := os.WriteFile(filepath.Join(d, ".git"), []byte("gitdir: x"), 0o000); err != nil { // #nosec G306 -- a fixture
				t.Fatal(err)
			}
			if os.Geteuid() == 0 {
				t.Skip("root reads a mode-000 pointer")
			}
			return d
		}, "unreadable"},
	} {
		t.Run(name, func(t *testing.T) {
			b := WorktreeBinding(c.plant(t))
			if !b.Unusable {
				t.Fatalf("want an unusable binding, got %+v", b)
			}
			if b.Code != c.code {
				t.Errorf("code %q, want %q (why: %q)", b.Code, c.code, b.NotTrusted)
			}
			if b.NotTrusted == "" {
				t.Error("the free text stays for the operator's terminal")
			}
			// A fixed code names no path, no errno and no part of the worktree's directory (cli#4795 item 4: the closed set, not a
			// character check).
			if !closedCodes4795[b.Code] {
				t.Errorf("code %q is not in the closed set", b.Code)
			}
		})
	}
}

// A usable or absent binding carries no code.
func TestWorktreeBindingCodeIsEmptyWhenNotRefused4789(t *testing.T) {
	if b := WorktreeBinding(t.TempDir()); b.Code != "" || b.Unusable {
		t.Errorf("no binding: %+v", b)
	}
	if b := WorktreeBinding(plainWith4771(t, bindingFileName, goodBinding4771, 0o700, 0o600)); b.Code != "" || b.Unusable {
		t.Errorf("a trusted binding: %+v", b)
	}
}
