//go:build !windows

package orca

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/bindingcache"
)

// The host plan's discovery reads each worktree's binding through the trusted reader: a planted file is reported as
// "not trusted" with the reason, and is never a worktree with no binding, never the generic git-inventory failure
// (cli#4771 slice B).
func TestHostInventoryReadsBindingsThroughTheTrustedReader4771(t *testing.T) {
	rows := []hostPlanWorker{{Worker: "Iris", ID: "id-iris", Repo: "", Family: "codex"}}
	discover := func(t *testing.T, repo string) error {
		t.Helper()
		rows[0].Repo = repo
		done := make(chan error, 1)
		go func() {
			_, err := discoverHostInventory(context.Background(), rows, hostDiscoveryRunner1635(repo))
			done <- err
		}()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("discovery waited")
			return nil
		}
	}
	binding := func(repo string) string { return filepath.Join(repo, ".git", bindingFileName) }
	body := `{"workerId":"id-iris","sessionId":"s","appId":"a","server":"https://x"}`
	plant := func(t *testing.T, repo string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(binding(repo), []byte(body), 0o600); err != nil { // #nosec G306 -- a fixture
			t.Fatal(err)
		}
		if err := os.Chmod(binding(repo), mode); err != nil {
			t.Fatal(err)
		}
	}
	if repo := hostRepo1635(t); true {
		plant(t, repo, 0o600)
		if err := discover(t, repo); err != nil {
			t.Fatalf("a trusted binding reads as before: %v", err)
		}
	}
	for name, mk := range map[string]func(t *testing.T, repo string){
		"group-writable":  func(t *testing.T, repo string) { plant(t, repo, 0o660) },
		"others-writable": func(t *testing.T, repo string) { plant(t, repo, 0o602) },
		"FIFO": func(t *testing.T, repo string) {
			if err := syscall.Mkfifo(binding(repo), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"symbolic link": func(t *testing.T, repo string) {
			real := filepath.Join(t.TempDir(), "real")
			if err := os.WriteFile(real, []byte(body), 0o600); err != nil { // #nosec G306 -- a fixture
				t.Fatal(err)
			}
			if err := os.Symlink(real, binding(repo)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo := hostRepo1635(t)
			mk(t, repo)
			err := discover(t, repo)
			if err == nil || !strings.Contains(err.Error(), "not trusted") {
				t.Fatalf("a planted binding is named not trusted, never the generic inventory failure: %v", err)
			}
		})
	}
	t.Run("another owner, with both uids", func(t *testing.T) {
		repo := hostRepo1635(t)
		plant(t, repo, 0o600)
		prev := cacheReader
		cacheReader = bindingcache.Reader{UID: func() int { return os.Geteuid() + 1 }}
		t.Cleanup(func() { cacheReader = prev })
		err := discover(t, repo)
		if err == nil || !strings.Contains(err.Error(), "owned by another user (uid") || !strings.Contains(err.Error(), "read as uid") {
			t.Fatalf("names both uids: %v", err)
		}
	})
}
