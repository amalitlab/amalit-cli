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
		if len(fires) != 1 || !fires[0].HeldSince.Equal(t0) || fires[0].Reason != "family-mismatch" {
			t.Fatalf("fires = %+v, want one held since %v, reason family-mismatch", fires, t0)
		}
	})
	t.Run("turning into screen-unknown", func(t *testing.T) {
		var fires []NoScreenEpisode
		tr := newTracker(&fires)
		for m := 0; m < 8; m++ {
			tr.Observe(mismatch(m))
		}
		cycles(tr, t0, 8, 15, "ticks:1")
		if len(fires) != 1 || fires[0].Reason != HoldScreenUnknown {
			t.Fatalf("fires = %+v, want one with the newest reason", fires)
		}
	})
}

// Every hold that is emitted carries both families, on the path that produces
// them; no other event does.
func TestFamilyMismatchEventsCarryBothFamilies4017(t *testing.T) {
	check := func(t *testing.T, h *harness, held int) {
		t.Helper()
		n := 0
		for _, e := range h.events {
			if e.Reason == "family-mismatch" || e.Reason == StopDropped {
				n++
				if e.TerminalFamily != "claude" || e.ConfigFamily != "codex" || e.LaunchedFamily != "" {
					t.Errorf("event %+v, want terminal claude, config codex, nothing launched", e)
				}
			}
		}
		if n != held {
			t.Errorf("family events = %d, want %d: %+v", n, held, h.events)
		}
	}
	t.Run("batch", func(t *testing.T) {
		h := newHarness(t)
		h.r.TUI = "codex"
		h.deliver(h.batch())
		check(t, h, 1)
	})
	t.Run("wake", func(t *testing.T) {
		h := newHarness(t)
		h.r.TUI = "codex"
		h.deliverWake(h.wake(tick("tk1", tickAt)))
		check(t, h, 1)
	})
	t.Run("halt", func(t *testing.T) {
		h := newHarness(t)
		h.r.TUI = "codex"
		h.d.StopDrops = nil // the dropped notice is still emitted, as unrecorded
		h.deliverWake(h.wake(stopReason("ev1", "HALT", "STOP")))
		n := 0
		for _, e := range h.events {
			if e.TerminalFamily == "claude" && e.ConfigFamily == "codex" {
				n++
			}
		}
		if n != 2 {
			t.Errorf("want the hold and the dropped HALT to carry both families: %+v", h.events)
		}
	})
	t.Run("a launch record that overrides the config", func(t *testing.T) {
		h := newHarness(t)
		h.r.TUI, h.r.ConfiguredTUI, h.r.TUIFromLaunch = "codex", "claude", true
		h.deliver(h.batch())
		e := h.events[len(h.events)-1]
		if e.Reason != "family-mismatch" || e.TerminalFamily != "claude" || e.ConfigFamily != "claude" || e.LaunchedFamily != "codex" {
			t.Fatalf("event %+v, want terminal claude, config claude, launched codex", e)
		}
	})
	t.Run("another hold", func(t *testing.T) {
		h := newHarness(t)
		h.r.TUI = "claude"
		h.orca.screens["term_j"] = []*orcaterm.Screen{screen([]string{"Do you want to proceed?", "❯ 1. Yes", "  2. No"})}
		h.wantHold(h.deliver(h.batch()), HoldQuestion)
		if len(h.events) == 0 {
			t.Fatal("no event to check")
		}
		for _, e := range h.events {
			if e.TerminalFamily != "" || e.ConfigFamily != "" || e.LaunchedFamily != "" {
				t.Fatalf("event %+v carries families", e)
			}
		}
	})
}

// The whole path: a real Deliverer hold, through the status book.
func TestFamilyMismatchReachesTheStatusSnapshot4017(t *testing.T) {
	h := newHarness(t)
	h.r.TUI = "codex"
	dir := t.TempDir()
	book := NewStatusBook(dir)
	h.d.Emit = book.Observe
	h.deliver(h.batch())
	if err := book.Step(h.now, StepRead); err != nil {
		t.Fatal(err)
	}
	st, err := ReadStatus(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := st.Workers[workerID].FamilyMismatch
	if m == nil || *m != (FamilyMismatch{Terminal: "claude", Config: "codex"}) {
		t.Fatalf("familyMismatch = %+v", m)
	}
}

// cli#4057: the expected family may be the config's or the last launch's, so
// the gloss names neither.
func TestFamilyMismatchHasAHoldGloss4017(t *testing.T) {
	want := "family-mismatch: its agent family differs from the one expected"
	if got := holdText(HoldFamilyMismatch); got != want {
		t.Fatalf("holdText = %q, want %q", got, want)
	}
}
