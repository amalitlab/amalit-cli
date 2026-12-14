package delivery

import (
	"context"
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
	// The capture is read the way production reads it.
	sc := orcaterm.NewClient(func(context.Context, []string) orcaterm.Result {
		return orcaterm.Result{Stdout: string(b)}
	}).ReadScreen(context.Background(), "term_capture")
	if sc == nil {
		t.Fatalf("capture %s did not decode", name)
	}
	return sc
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

// Typed text, a running turn, a permission prompt and a notice above the box
// still hold in that mode, each for its own reason.
func TestManualModeHoldsStillHold3863(t *testing.T) {
	for name, want := range map[string]struct {
		kind   Kind
		reason string
	}{
		"manual-typed":       {Held, HoldDraft},
		"manual-thinking":    {Deferred, "busy"},
		"manual-working":     {Deferred, "busy"},
		"permission":         {Held, "question"},
		"manual-after-erase": {Deferred, "busy"},
		"manual-cycled":      {Deferred, "busy"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.orca.screens["term_j"] = []*orcaterm.Screen{manualScreen3863(t, name)}
			o := h.deliver(h.batch())
			if o.Kind != want.kind || o.Reason != want.reason {
				t.Errorf("outcome %+v, want %s/%s", o, want.kind, want.reason)
			}
			h.wantNoSend()
		})
	}
}
