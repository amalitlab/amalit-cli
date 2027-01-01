//go:build !windows

package hostpoller

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
)

// The poller's stop/end checks and the relaunch act on the binding a worktree names; a binding that was found and not believed
// is a refusal that says why, never "no binding" (cli#4771). The read itself is delivery.WorktreeBinding's; here the consumer.

func plantedPlain4771(t *testing.T, mode os.FileMode) string {
	t.Helper()
	dir := t.TempDir()
	cache := filepath.Join(dir, ".hadron-team")
	if err := os.Mkdir(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(cache, "hadron-team-session.json")
	if err := os.WriteFile(p, []byte(`{"workerId":"w1","sessionId":"s1","appId":"a1","server":"https://x"}`), 0o600); err != nil { // #nosec G306 -- a fixture
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestEndCheckRefusesAnUntrustedBindingWithTheReason4771(t *testing.T) {
	loose := plantedPlain4771(t, 0o660)
	p := &Poller{bound: delivery.WorktreeBinding}
	ok, why := p.endBinding(loose, "w1", "s1")
	// The reason is reported to the server, so it names the fixed code and not the path or the words (cli#4789).
	if ok || !strings.Contains(why, "not trusted") || !strings.Contains(why, "loose_mode") || strings.Contains(why, loose) {
		t.Fatalf("a loose-mode binding naming the worker must not associate the terminal, and must say why by its code: %v %q", ok, why)
	}
	if strings.Contains(why, "bound to no worker") {
		t.Errorf("an untrusted binding is never read as no binding: %q", why)
	}
	good := plantedPlain4771(t, 0o600)
	if ok, why := p.endBinding(good, "w1", "s1"); !ok {
		t.Errorf("a trusted binding naming the worker and session associates as before: %q", why)
	}
}

func TestRelaunchRefusesAnUntrustedBindingWithTheReason4771(t *testing.T) {
	if _, err := worktreeRelaunchBinding(plantedPlain4771(t, 0o660)); err == nil || !strings.Contains(err.Error(), "not trusted") || !strings.Contains(err.Error(), "group or others") {
		t.Fatalf("a loose-mode binding is a refusal with the reason, not a relaunch as its identity: %v", err)
	}
	b, err := worktreeRelaunchBinding(plantedPlain4771(t, 0o600))
	if err != nil || !b.Usable || b.WorkerID != "w1" || b.Server != "https://x" {
		t.Errorf("a trusted complete binding is what relaunch acts as, unchanged: %+v %v", b, err)
	}
	if b, err := worktreeRelaunchBinding(t.TempDir()); err != nil || b.Usable {
		t.Errorf("no binding is still no binding: %+v %v", b, err)
	}
}
