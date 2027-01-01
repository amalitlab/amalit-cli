//go:build !windows

package filterreport

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/bindingcache"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// The filter report's readers of a worktree's binding go through the trusted reader (cli#4771 slice B): a planted file is
// "not trusted", never "unreadable" and never another worker's binding; an old incomplete binding still reads.

const full4771 = `{"workerId":"w1","appId":"a1","server":"https://x"}`

func within4771(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the read waited")
	}
}

func TestReadBindingIsRefusedNotTrustedWhenPlanted4771(t *testing.T) {
	layouts := map[string]func(t *testing.T, mode os.FileMode) (tree, file string){
		"git dir": func(t *testing.T, mode os.FileMode) (string, string) {
			d := t.TempDir()
			p := filepath.Join(d, ".git", "hadron-team-session.json")
			write(t, p, full4771)
			_ = os.Chmod(p, mode)
			return d, p
		},
		"plain dir": func(t *testing.T, mode os.FileMode) (string, string) {
			d := t.TempDir()
			p := filepath.Join(d, ".hadron-team", "hadron-team-session.json")
			write(t, p, full4771)
			_ = os.Chmod(p, mode)
			return d, p
		},
	}
	for name, mk := range layouts {
		t.Run(name, func(t *testing.T) {
			tree, _ := mk(t, 0o600)
			if b, err := ReadBinding(tree); err != nil || b.WorkerID != "w1" {
				t.Fatalf("a trusted binding reads as before: %+v %v", b, err)
			}
			tree, _ = mk(t, 0o660)
			if _, err := ReadBinding(tree); !errors.Is(err, ErrBindingNotTrusted) {
				t.Errorf("group-writable: want not trusted, got %v", err)
			}
			tree, _ = mk(t, 0o602)
			if _, err := ReadBinding(tree); !errors.Is(err, ErrBindingNotTrusted) {
				t.Errorf("others-writable: want not trusted, got %v", err)
			}
			tree, p := mk(t, 0o600)
			_ = os.Remove(p)
			if err := syscall.Mkfifo(p, 0o600); err != nil {
				t.Fatal(err)
			}
			within4771(t, func() {
				if _, err := ReadBinding(tree); !errors.Is(err, ErrBindingNotTrusted) {
					t.Errorf("FIFO: want not trusted, got %v", err)
				}
			})
			tree, p = mk(t, 0o600)
			_ = os.Remove(p)
			real := filepath.Join(t.TempDir(), "real")
			write(t, real, full4771)
			if err := os.Symlink(real, p); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadBinding(tree); !errors.Is(err, ErrBindingNotTrusted) {
				t.Errorf("symbolic link: want not trusted, got %v", err)
			}
			tree, _ = mk(t, 0o600)
			prev := cacheReader
			cacheReader = bindingcache.Reader{UID: func() int { return os.Geteuid() + 1 }}
			_, err := ReadBinding(tree)
			cacheReader = prev
			if !errors.Is(err, ErrBindingNotTrusted) {
				t.Errorf("another owner: want not trusted, got %v", err)
			}
		})
	}
	t.Run("an old incomplete binding still reads", func(t *testing.T) {
		d := t.TempDir()
		write(t, filepath.Join(d, ".git", "hadron-team-session.json"), `{"workerId":"w1"}`)
		if b, err := ReadBinding(d); err != nil || b.WorkerID != "w1" || b.AppID != "" {
			t.Errorf("legacy binding: %+v %v", b, err)
		}
	})
}

// A nested directory's planted cache is a refusal and never falls through to the enclosing worker; an ENCLOSING plain directory's
// cache is never adopted at all (a cache planted in a parent is no worker's ambient binding).
func TestReadNearestBindingNeverReadsAParentsPlainCache4771(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".hadron-team", "hadron-team-session.json"), full4771)
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadNearestBinding(child); err == nil {
		t.Fatalf("a parent's plain cache must not be read: %+v", b)
	}
	if b, err := ReadNearestBinding(root); err != nil || b.WorkerID != "w1" {
		t.Errorf("the plain directory itself reads: %+v %v", b, err)
	}
	// a loose binding where the walk starts is refused as not trusted, not "unreadable" and not the enclosing worker
	write(t, filepath.Join(child, ".hadron-team", "hadron-team-session.json"), `{"workerId":"other"}`)
	_ = os.Chmod(filepath.Join(child, ".hadron-team", "hadron-team-session.json"), 0o666)
	if _, err := ReadNearestBinding(child); !errors.Is(err, ErrBindingNotTrusted) {
		t.Errorf("a planted nested cache is not trusted: %v", err)
	}
}

// The report names a terminal whose binding was found and not believed, as a row with no worker and the fixed note; it is never
// dropped as if it had no binding, and never attributed to a worker.
func TestScanNamesAnUntrustedBindingNeverDropsIt4771(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, ".hadron-team", "hadron-team-session.json")
	write(t, p, `{"workerId":"w1","appId":"app1","server":"https://test"}`)
	if err := os.Chmod(p, 0o666); err != nil {
		t.Fatal(err)
	}
	c := orcaterm.NewReadOnlyClient(func(context.Context, []string) orcaterm.Result {
		return orcaterm.Result{Stdout: `{"ok":true,"result":{"terminals":[{"handle":"term1","worktreePath":` + strconv.Quote(root) + `}]}}`}
	})
	terms, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := Scan(context.Background(), c, terms, []Target{{Name: "Joost", ID: "w1"}}, "https://test", t.TempDir(), os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].UntrustedSeen || rows[0].Note != NoteBindingNotTrusted || rows[0].Classification != "UNREADABLE" || rows[0].Worker != "" || rows[0].Terminal != "term1" {
		t.Fatalf("a planted binding is named, with no worker: %+v", rows)
	}
}

func TestReadNearestBindingSaysAParentPlainCacheIsNotRead4771(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".hadron-team", "hadron-team-session.json"), full4771)
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadNearestBinding(child); !errors.Is(err, ErrParentPlainBoundary) {
		t.Errorf("a typed boundary, so the caller can say why: %v", err)
	}
}

// A terminal's handle and worktree path are the terminal's own text: the refused-binding row scrubs control characters. A
// control character becomes one space, and the rest of the text is kept as it is.
func TestScanScrubsTheRefusedRow4771(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "w\x1b[2Jx")
	p := filepath.Join(root, ".hadron-team", "hadron-team-session.json")
	write(t, p, full4771)
	if err := os.Chmod(p, 0o666); err != nil { // #nosec G302 -- a fixture: a binding writable by others is what the test plants
		t.Fatal(err)
	}
	// The listing rejects a control character in a handle, so the terminals are built directly: Scan must still scrub both.
	c := orcaterm.NewReadOnlyClient(func(context.Context, []string) orcaterm.Result { return orcaterm.Result{} })
	terms := []orcaterm.Terminal{{Handle: "t\x1b[31m1", WorktreePath: root}}
	rows, err := Scan(context.Background(), c, terms, nil, "https://test", t.TempDir(), os.Getuid())
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %+v", err, rows)
	}
	// One space (\x20) stands for the one control character (\x1b); the rest of each text is kept as it is.
	if want := filepath.Join(base, "w\x20[2Jx"); rows[0].Worktree != want {
		t.Errorf("worktree: the control character is one space, the rest kept:\n got %q\nwant %q", rows[0].Worktree, want)
	}
	if want := "t\x20[31m1"; rows[0].Terminal != want {
		t.Errorf("terminal handle: got %q, want %q", rows[0].Terminal, want)
	}
}

// The path-only case, through the listing: a plain path and handle reach the refused row unchanged.
func TestScanKeepsAPlainRefusedRowAsListed4793(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, ".hadron-team", "hadron-team-session.json")
	write(t, p, full4771)
	if err := os.Chmod(p, 0o666); err != nil { // #nosec G302 -- a fixture: a binding writable by others is what the test plants
		t.Fatal(err)
	}
	c := orcaterm.NewReadOnlyClient(func(context.Context, []string) orcaterm.Result {
		return orcaterm.Result{Stdout: `{"ok":true,"result":{"terminals":[{"handle":"term-1","worktreePath":` + strconv.Quote(root) + `}]}}`}
	})
	terms, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := Scan(context.Background(), c, terms, nil, "https://test", t.TempDir(), os.Getuid())
	if err != nil || len(rows) != 1 || rows[0].Worktree != root || rows[0].Terminal != "term-1" {
		t.Fatalf("a plain path and handle are kept exactly: %v %+v", err, rows)
	}
}

// The scan says whether a refused terminal was seen, so the caller does not infer it from the rows' display fields.
func TestScanReportSaysWhetherARefusedTerminalWasSeen4793(t *testing.T) {
	c := orcaterm.NewReadOnlyClient(func(context.Context, []string) orcaterm.Result { return orcaterm.Result{} })
	planted := t.TempDir()
	p := filepath.Join(planted, ".hadron-team", "hadron-team-session.json")
	write(t, p, full4771)
	if err := os.Chmod(p, 0o666); err != nil { // #nosec G302 -- a fixture: a binding writable by others is what the test plants
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		terms []orcaterm.Terminal
		want  bool
	}{
		"a planted binding":  {[]orcaterm.Terminal{{Handle: "t1", WorktreePath: planted}}, true},
		"no binding at all":  {[]orcaterm.Terminal{{Handle: "t1", WorktreePath: t.TempDir()}}, false},
		"no terminal":        {nil, false},
		"a terminal, no dir": {[]orcaterm.Terminal{{Handle: "t1"}}, false},
	} {
		rep, err := ScanReport(context.Background(), c, tc.terms, nil, "https://test", t.TempDir(), os.Getuid())
		if err != nil || rep.UntrustedSeen != tc.want {
			t.Errorf("%s: want UntrustedSeen=%v, got %v (%v)", name, tc.want, rep.UntrustedSeen, err)
		}
		if tc.want && (len(rep.Rows) != 1 || rep.Rows[0].UntrustedSeen) {
			t.Errorf("%s: the refused row is its own row, and not the flagged one: %+v", name, rep.Rows)
		}
	}
}

// A binding that is found and believed but is not this server's, or cannot be read at all, is not an untrusted binding: the scan
// does not count it (UntrustedSeen stays false) and reports no row for it.
func TestScanReportDoesNotCountAMismatchedOrUnreadableBinding4799(t *testing.T) {
	c := orcaterm.NewReadOnlyClient(func(context.Context, []string) orcaterm.Result { return orcaterm.Result{} })
	mismatch := t.TempDir()
	write(t, filepath.Join(mismatch, ".hadron-team", "hadron-team-session.json"), `{"workerId":"w1","appId":"a1","server":"https://other.example"}`)
	notJSON := t.TempDir()
	write(t, filepath.Join(notJSON, ".hadron-team", "hadron-team-session.json"), "not json")
	fifoGit := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(fifoGit, ".git"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"another server's binding": mismatch, "a binding that is not JSON": notJSON, "a FIFO .git": fifoGit} {
		var rep Report
		within4771(t, func() {
			var err error
			rep, err = ScanReport(context.Background(), c, []orcaterm.Terminal{{Handle: "t1", WorktreePath: dir}}, []Target{{Name: "Joost", ID: "w1"}}, "https://test", t.TempDir(), os.Getuid())
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		})
		if rep.UntrustedSeen || len(rep.Rows) != 0 {
			t.Errorf("%s: not counted as an untrusted binding, and no row: %+v", name, rep)
		}
	}
}
