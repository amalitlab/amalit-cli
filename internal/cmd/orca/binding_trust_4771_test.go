//go:build !windows

package orca

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/bindingcache"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// BoundAt feeds `orca status` and the duplicate-tab sweep that closes tabs: it reads through the one trusted reader, and a binding
// that was found and not believed answers (Bound{NotTrusted}, false), never a quiet "no binding" (cli#4771).

func gitTree4771(t *testing.T, plant func(gitDir string)) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	tree := t.TempDir()
	if out, err := exec.Command("git", "-C", tree, "init", "-q").CombinedOutput(); err != nil { // #nosec G204 -- a fixture
		t.Fatalf("git init: %v %s", err, out)
	}
	plant(filepath.Join(tree, ".git"))
	return tree
}

const body4771 = `{"workerId":"w1","workerName":"One","appId":"a1"}`

func file4771(t *testing.T, mode os.FileMode) func(string) {
	return func(git string) {
		p := filepath.Join(git, "hadron-team-session.json")
		if err := os.WriteFile(p, []byte(body4771), 0o600); err != nil { // #nosec G306 -- a fixture
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
}

func boundWithin4771(t *testing.T, tree string) (Bound, bool) {
	t.Helper()
	type res struct {
		b  Bound
		ok bool
	}
	done := make(chan res, 1)
	go func() { b, ok := BoundAt(context.Background(), tree); done <- res{b, ok} }()
	select {
	case r := <-done:
		return r.b, r.ok
	case <-time.After(10 * time.Second):
		t.Fatal("BoundAt waited")
		return Bound{}, false
	}
}

func TestBoundAtReadsThroughTheTrustedReader4771(t *testing.T) {
	if b, ok := boundWithin4771(t, gitTree4771(t, file4771(t, 0o600))); !ok || b.WorkerID != "w1" || b.WorkerName != "One" || b.AppID != "a1" || b.NotTrusted != "" {
		t.Fatalf("a trusted binding reads as before: %+v %v", b, ok)
	}
	if b, ok := boundWithin4771(t, gitTree4771(t, func(string) {})); ok || b.NotTrusted != "" {
		t.Errorf("no binding is no binding, not untrusted: %+v %v", b, ok)
	}
	for name, c := range map[string]struct {
		plant func(t *testing.T) string
		why   string
	}{
		"group-writable": {func(t *testing.T) string { return gitTree4771(t, file4771(t, 0o660)) }, "can be written by group or others"},
		"FIFO": {func(t *testing.T) string {
			return gitTree4771(t, func(git string) {
				if err := syscall.Mkfifo(filepath.Join(git, "hadron-team-session.json"), 0o600); err != nil {
					t.Fatal(err)
				}
			})
		}, "not a regular file"},
		"symbolic link": {func(t *testing.T) string {
			return gitTree4771(t, func(git string) {
				real := filepath.Join(t.TempDir(), "real")
				_ = os.WriteFile(real, []byte(body4771), 0o600) // #nosec G306 -- a fixture
				if err := os.Symlink(real, filepath.Join(git, "hadron-team-session.json")); err != nil {
					t.Fatal(err)
				}
			})
		}, "symbolic link"},
		"oversize": {func(t *testing.T) string {
			return gitTree4771(t, func(git string) {
				_ = os.WriteFile(filepath.Join(git, "hadron-team-session.json"), []byte(strings.Repeat("x", boundLimit+1)), 0o600) // #nosec G306 -- a fixture
			})
		}, "larger than"},
	} {
		t.Run(name, func(t *testing.T) {
			b, ok := boundWithin4771(t, c.plant(t))
			if ok || b.WorkerID != "" || !strings.Contains(b.NotTrusted, c.why) {
				t.Errorf("must be refused naming %q and supply no identity: %+v %v", c.why, b, ok)
			}
		})
	}
	t.Run("another owner, with both uids", func(t *testing.T) {
		tree := gitTree4771(t, file4771(t, 0o600))
		prev := cacheReader
		cacheReader = bindingcache.Reader{UID: func() int { return os.Geteuid() + 1 }}
		t.Cleanup(func() { cacheReader = prev })
		b, ok := boundWithin4771(t, tree)
		if ok || !strings.Contains(b.NotTrusted, "owned by another user (uid") || !strings.Contains(b.NotTrusted, "read as uid") {
			t.Errorf("a host running as another user holds with the typed reason: %+v %v", b, ok)
		}
	})
}

// A worker whose worktree holds a binding that was not believed is shown as "not trusted", not as a host with no terminal.
func TestStatusNamesAnUntrustedBindingInsteadOfNoTerminal4771(t *testing.T) {
	why := "/x/.git/hadron-team-session.json can be written by group or others"
	env := Env{BoundAt: func(_ context.Context, wt string) (Bound, bool) {
		if wt == "/bad" {
			return Bound{NotTrusted: why}, false
		}
		return Bound{}, false
	}, Now: time.Now}
	terms := []orcaterm.Terminal{{Handle: "t1", WorktreePath: "/bad"}, {Handle: "t2", WorktreePath: "/none"}}
	res := observe(context.Background(), nil, env, terms, newBindings(context.Background(), env, terms), target{worker: Worker{ID: "w1", Name: "One"}})
	if !strings.Contains(res.Detail, "not trusted") || !strings.Contains(res.Detail, "group or others") {
		t.Fatalf("the status names the untrusted binding: %q", res.Detail)
	}
	env.BoundAt = func(context.Context, string) (Bound, bool) { return Bound{}, false }
	res = observe(context.Background(), nil, env, terms, newBindings(context.Background(), env, terms), target{worker: Worker{ID: "w1", Name: "One"}})
	if strings.Contains(res.Detail, "not trusted") {
		t.Errorf("with no untrusted binding nothing is said: %q", res.Detail)
	}
}
