package orcaterm

import (
	"context"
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
	// The capture is read the way production reads it.
	sc := NewClient(func(context.Context, []string) Result {
		return Result{Stdout: string(b)}
	}).ReadScreen(context.Background(), "term_capture")
	if sc == nil {
		t.Fatalf("capture %s did not decode", name)
	}
	return sc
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

// An empty composer that delivery still holds, because what sits above the box
// is no finished turn: Claude's erase notice, and the auto-mode notice left
// behind by cycling back to manual mode. The footer is read; the idle proof is
// what it is under any other footer.
func TestManualModeNoticeAboveTheBoxStaysUnproven3863(t *testing.T) {
	now := time.Now()
	for _, name := range []string{"manual-after-erase", "manual-cycled"} {
		t.Run(name, func(t *testing.T) {
			sc := manualScreen(t, name)
			if got, _ := ReadComposerAt(sc, "claude", now); got != ComposerEmpty {
				t.Errorf("ReadComposerAt = %q, want empty", got)
			}
			if got, reason := IdleProofAt(sc, "claude", now); got != Unknown || reason != "unrecognized-chrome" {
				t.Errorf("IdleProofAt = %q (%s), want unknown (unrecognized-chrome)", got, reason)
			}
			obs := Classify(Terminal{Connected: true, Writable: true}, sc, now)
			if obs.Status != "locked" || obs.Prompt != "empty" || obs.Reason != "unrecognized" {
				t.Errorf("Classify = %s/%s/%s, want locked/empty/unrecognized", obs.Status, obs.Prompt, obs.Reason)
			}
		})
	}
}

// Each held screen is held for its own reason, not because the footer went
// unread. The permission prompt replaces the box, so it has no footer.
func TestManualModeRunningTurnStaysHeld3863(t *testing.T) {
	now := time.Now()
	for name, want := range map[string]struct {
		live           Liveness
		why            string
		status, prompt string
	}{
		"manual-thinking": {Busy, "running-turn", "busy", "empty"},
		"manual-working":  {Unknown, "unrecognized-chrome", "locked", "empty"},
		"manual-typed":    {Idle, "completed-turn", "locked", "not_empty"},
		"permission":      {Unknown, "no-prompt-box", "locked", "menu"},
	} {
		t.Run(name, func(t *testing.T) {
			sc := manualScreen(t, name)
			if got, why := IdleProofAt(sc, "claude", now); got != want.live || why != want.why {
				t.Errorf("IdleProofAt = %q (%s), want %q (%s)", got, why, want.live, want.why)
			}
			obs := Classify(Terminal{Connected: true, Writable: true}, sc, now)
			if string(obs.Status) != want.status || string(obs.Prompt) != want.prompt {
				t.Errorf("Classify = %s/%s/%s, want %s/%s", obs.Status, obs.Prompt, obs.Reason, want.status, want.prompt)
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
		"plan mode":              manualScreen(t, "plan-mode"),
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
