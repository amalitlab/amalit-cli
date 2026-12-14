package delivery

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// codexCapture3881 is a live Codex 0.174.0 screen (internal/orcaterm/testdata).
func codexCapture3881(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile("../orcaterm/testdata/codex-collapsed-3881/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct{ Terminal struct{ Tail []string } }
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r.Result.Terminal.Tail
}

// cli#3881: a due wake is delivered to an idle Codex session whose finished
// turn folded its work above the answer.
func TestDeliversIntoACodexWithACollapsedTurn3881(t *testing.T) {
	h := newHarness(t)
	h.r.TUI = "codex"
	h.orca.terms[0].AgentIdentity = ptr("codex")
	h.orca.screens["term_j"] = []*orcaterm.Screen{screen(codexCapture3881(t, "command-one-word-tip"))}
	o := h.deliver(h.batch())
	if o.Kind != Delivered || len(h.orca.sends) != 1 {
		t.Fatalf("outcome %+v sends %d holds %+v", o, len(h.orca.sends), h.server.holds)
	}
}

// Under that same finished turn, a prompt just submitted (no `Working` row
// yet) and a streaming answer are both left alone.
func TestHoldsACodexThatHasStartedAgain3881(t *testing.T) {
	for _, name := range []string{"submitted-no-working-row", "streaming-list"} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.r.TUI = "codex"
			h.orca.terms[0].AgentIdentity = ptr("codex")
			h.orca.screens["term_j"] = []*orcaterm.Screen{screen(codexCapture3881(t, name))}
			if o := h.deliver(h.batch()); o.Kind == Delivered {
				t.Fatalf("outcome %+v", o)
			}
			h.wantNoSend()
		})
	}
}
