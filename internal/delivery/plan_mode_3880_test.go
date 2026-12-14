package delivery

import (
	"slices"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// cli#3880: delivery holds in plan mode, names it, and types nothing: not the
// line, not an Enter on its own leftover, not a backspace.
func TestPlanModeHoldsByName3880(t *testing.T) {
	footer := func(t *testing.T, line string) *orcaterm.Screen {
		sc := manualScreen3863(t, "plan-mode")
		tail := slices.Clone(sc.Tail)
		tail[len(tail)-1] = line
		return &orcaterm.Screen{Source: sc.Source, Tail: tail}
	}
	for name, screen := range map[string]func(t *testing.T) *orcaterm.Screen{
		"captured": func(t *testing.T) *orcaterm.Screen { return manualScreen3863(t, "plan-mode") },
		"no trailing segment": func(t *testing.T) *orcaterm.Screen {
			return footer(t, "  ⏸ plan mode on (shift+tab to cycle)")
		},
		"a person's draft": func(t *testing.T) *orcaterm.Screen {
			sc := manualScreen3863(t, "plan-mode")
			sc.Draft = "not yet"
			return sc
		},
		"our own leftover": func(t *testing.T) *orcaterm.Screen {
			sc := manualScreen3863(t, "plan-mode")
			sc.Draft = OwnPrefixes[0] + " an older line"
			return sc
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.orca.screens["term_j"] = []*orcaterm.Screen{screen(t)}
			o := h.deliver(h.batch())
			if o.Kind != Held || o.Reason != "plan-mode" {
				t.Errorf("outcome %+v, want held/plan-mode", o)
			}
			h.wantNoSend()
		})
	}
}
