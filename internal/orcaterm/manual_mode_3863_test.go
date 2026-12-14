package orcaterm

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func manualScreen(t *testing.T, name string) *Screen {
	t.Helper()
	b, err := os.ReadFile("testdata/manual-mode-3863/" + name + ".json")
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
	return &Screen{Source: s.Source, Tail: s.Tail, Draft: s.Draft}
}

// cli#3863: an empty composer over manual mode's footer is empty, and idle
// when no turn is running.
func TestManualModeEmptyComposerIsIdle3863(t *testing.T) {
	now := time.Now()
	for _, name := range []string{"manual-fresh", "manual-hint", "manual-done", "manual-shell"} {
		t.Run(name, func(t *testing.T) {
			sc := manualScreen(t, name)
			if got, _ := ReadComposerAt(sc, "claude", now); got != ComposerEmpty {
				t.Errorf("ReadComposerAt = %q, want empty", got)
			}
			if got, reason := IdleProofAt(sc, "claude", now); got != Idle {
				t.Errorf("IdleProofAt = %q (%s), want idle", got, reason)
			}
			obs := Classify(Terminal{Connected: true, Writable: true}, sc, now)
			if obs.Status != "idle" || obs.Prompt != "empty" {
				t.Errorf("Classify = %s/%s/%s, want idle/empty", obs.Status, obs.Prompt, obs.Reason)
			}
		})
	}
}

// The footer is under an empty box here too, but what sits above it is not a
// finished turn: the composer reads empty and the idle proof is as before.
func TestManualModeEraseNoticeStaysUnproven3863(t *testing.T) {
	sc := manualScreen(t, "manual-after-erase")
	if got, _ := ReadComposerAt(sc, "claude", time.Now()); got != ComposerEmpty {
		t.Errorf("ReadComposerAt = %q, want empty", got)
	}
}

func TestManualModeRunningTurnStaysHeld3863(t *testing.T) {
	now := time.Now()
	for _, name := range []string{"manual-thinking", "manual-working", "permission"} {
		t.Run(name, func(t *testing.T) {
			sc := manualScreen(t, name)
			if got, _ := IdleProofAt(sc, "claude", now); got == Idle {
				t.Error("IdleProofAt = idle, want it held")
			}
			if obs := Classify(Terminal{Connected: true, Writable: true}, sc, now); obs.Status == "idle" {
				t.Errorf("Classify = %s/%s/%s, want it held", obs.Status, obs.Prompt, obs.Reason)
			}
		})
	}
}

// Each variant changes one thing about a captured screen: the shape is closed.
func TestNearManualFooterStaysHeld3863(t *testing.T) {
	now := time.Now()
	base := manualScreen(t, "manual-done")
	last := len(base.Tail) - 1
	footer := func(s string) *Screen {
		tail := slices.Clone(base.Tail)
		tail[last] = s
		return &Screen{Source: base.Source, Tail: tail}
	}
	cases := map[string]*Screen{
		"a typed draft":          {Source: base.Source, Tail: base.Tail, Draft: "please rebase"},
		"a captured typed draft": manualScreen(t, "manual-typed"),
		"a second line below":    {Source: base.Source, Tail: append(slices.Clone(base.Tail), "  something else")},
		"text after the mode":    footer("  ⏸ manual mode on trailing"),
		"mode off":               footer("  ⏸ manual mode off"),
		"an unknown paused mode": footer("  ⏸ something else on"),
		"plan mode":              footer("  ⏸ plan mode on (shift+tab to cycle) · ← 1 agent"),
		"uncaptured cycle hint":  footer("  ⏸ manual mode on (shift+tab to cycle)"),
		"words before the mode":  footer("  the ⏸ manual mode on"),
	}
	for name, sc := range cases {
		t.Run(name, func(t *testing.T) {
			if got, _ := ReadComposerAt(sc, "claude", now); got == ComposerEmpty {
				t.Error("ReadComposerAt = empty, want it held")
			}
		})
	}
	// The base itself must be empty, or the cases above prove nothing.
	if !strings.Contains(base.Tail[last], "manual mode on") {
		t.Fatalf("fixture's last line is %q", base.Tail[last])
	}
	if got, _ := ReadComposerAt(base, "claude", now); got != ComposerEmpty {
		t.Errorf("ReadComposerAt(base) = %q, want empty", got)
	}
}
