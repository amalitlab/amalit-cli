package delivery

import (
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// cli#4017: a terminal whose known family differs from the config's tui was
// read, and the config is wrong. It is held by its own name, not as a screen
// that could not be trusted.
func TestFamilyMismatchIsHeldByName4017(t *testing.T) {
	cases := map[string]func(h *harness){
		"screen and identity agree": func(h *harness) { h.r.TUI = "codex" },
		"screen only": func(h *harness) {
			h.r.TUI = "codex"
			h.orca.terms[0].AgentIdentity = nil
		},
		"identity only": func(h *harness) {
			h.r.TUI = "codex"
			h.orca.screens["term_j"] = []*orcaterm.Screen{screen([]string{"nothing recognizable"})}
		},
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			set(h)
			h.wantHold(h.deliver(h.batch()), "family-mismatch")
			h.wantNoSend()
		})
		t.Run(name+", wake", func(t *testing.T) {
			h := newHarness(t)
			set(h)
			if o := h.deliverWake(h.wake(tick("tk1", tickAt))); o.Kind != Held || o.Reason != "family-mismatch" {
				t.Fatalf("outcome %+v, want held family-mismatch", o)
			}
			h.wantNoSend()
		})
	}
}

// The signals that say the screen could not be trusted keep their name.
func TestNoFamilyAndDisagreeingSignalsStayScreenUnknown4017(t *testing.T) {
	cases := map[string]func(h *harness){
		"no family at all": func(h *harness) {
			h.orca.terms[0].AgentIdentity = ptr("")
			h.orca.screens["term_j"] = []*orcaterm.Screen{screen([]string{"nothing recognizable"})}
		},
		"screen and identity disagree, config matches the identity": func(h *harness) {
			h.r.TUI = "codex"
			h.orca.terms[0].AgentIdentity = ptr("codex")
		},
		"screen and identity disagree, config matches the screen": func(h *harness) {
			h.orca.terms[0].AgentIdentity = ptr("codex")
		},
		"no configured tui and no identity": func(h *harness) {
			h.r.TUI = ""
			h.orca.terms[0].AgentIdentity = nil
		},
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			set(h)
			h.wantHold(h.deliver(h.batch()), HoldScreenUnknown)
			h.wantNoSend()
		})
	}
}

// A family-mismatch hold feeds the no-screen episode: the worker still gets no
// wakes, so the 15-minute alarm must not be lost with the rename.
func TestFamilyMismatchKeepsTheNoScreenEpisode4017(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	mismatch := func(m int) Event {
		e := held(t0.Add(time.Duration(m)*time.Minute), "w", "ticks:1")
		e.Reason = "family-mismatch"
		return e
	}
	t.Run("alone", func(t *testing.T) {
		var fires []NoScreenEpisode
		tr := newTracker(&fires)
		for m := 0; m <= 15; m++ {
			tr.Observe(mismatch(m))
		}
		if len(fires) != 1 || !fires[0].HeldSince.Equal(t0) {
			t.Fatalf("fires = %+v, want one held since %v", fires, t0)
		}
	})
	t.Run("continuing a screen-unknown run", func(t *testing.T) {
		var fires []NoScreenEpisode
		tr := newTracker(&fires)
		cycles(tr, t0, 0, 7, "ticks:1")
		for m := 8; m <= 15; m++ {
			tr.Observe(mismatch(m))
		}
		if len(fires) != 1 || !fires[0].HeldSince.Equal(t0) {
			t.Fatalf("fires = %+v, want one held since %v", fires, t0)
		}
	})
}
