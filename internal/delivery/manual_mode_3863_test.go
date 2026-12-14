package delivery

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

func manualScreen3863(t *testing.T, name string) *orcaterm.Screen {
	t.Helper()
	b, err := os.ReadFile("../orcaterm/testdata/manual-mode-3863/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct {
			Terminal struct {
				Source, Draft string
				Tail          []string
			}
		}
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	s := r.Result.Terminal
	return &orcaterm.Screen{Source: s.Source, Tail: s.Tail, Draft: s.Draft}
}

// cli#3863: a worker in manual mode with an empty composer is delivered to.
func TestDeliversInManualMode3863(t *testing.T) {
	for _, name := range []string{"manual-fresh", "manual-hint", "manual-done", "manual-shell"} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.orca.screens["term_j"] = []*orcaterm.Screen{manualScreen3863(t, name)}
			o := h.deliver(h.batch())
			if o.Kind != Delivered || len(h.orca.sends) != 1 {
				t.Fatalf("outcome %+v sends %d holds %+v", o, len(h.orca.sends), h.server.holds)
			}
		})
	}
}

// Typed text, a running turn and a permission prompt still hold in that mode.
func TestManualModeHoldsStillHold3863(t *testing.T) {
	for _, name := range []string{"manual-typed", "manual-thinking", "manual-working", "permission"} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.orca.screens["term_j"] = []*orcaterm.Screen{manualScreen3863(t, name)}
			o := h.deliver(h.batch())
			t.Logf("outcome %+v holds %+v", o, h.server.holds)
			if o.Kind == Delivered {
				t.Errorf("outcome %+v, want it held", o)
			}
			h.wantNoSend()
		})
	}
}
