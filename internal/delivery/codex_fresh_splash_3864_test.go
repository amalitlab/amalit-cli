package delivery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// cli#3864: a due wake for a Codex worker that has had no prompt yet is
// delivered, not deferred as busy.
func TestDeliversIntoAFreshCodexSession3864(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "orcaterm", "testdata", "try-hint-3852", "codex-fresh.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct{ Terminal struct{ Tail []string } }
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t)
	h.r.TUI = "codex"
	h.orca.terms[0].AgentIdentity = ptr("codex")
	h.orca.screens["term_j"] = []*orcaterm.Screen{screen(r.Result.Terminal.Tail)}
	o := h.deliver(h.batch())
	if o.Kind != Delivered || len(h.orca.sends) != 1 || len(h.server.acks) != 1 {
		t.Fatalf("outcome %+v sends %d acks %d holds %+v", o, len(h.orca.sends), len(h.server.acks), h.server.holds)
	}
}
