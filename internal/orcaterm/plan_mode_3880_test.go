package orcaterm

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// planFooters are the plan-mode footers cli#3880 reports, plus the running
// capture's.
var planFooters = []string{
	"  ⏸ plan mode on (shift+tab to cycle) · ← 1 agent",
	"  ⏸ plan mode on (shift+tab to cycle) · ← 2 agents",
	"  ⏸ plan mode on (shift+tab to cycle) · ← for agents",
	"  ⏸ plan mode on (shift+tab to cycle)",
	// A notice beside the footer on its row, with no "·" between them. Not
	// captured in plan mode: the manual and bypass modes' row shape (cli#3769).
	"  ⏸ plan mode on (shift+tab to cycle)          ✔ Update installed · /restart to apply",
	"  ⏸ plan mode on (shift+tab to cycle)  ✔ Update installed · Restart to update",
	"  ⏸ plan mode on          new task? /clear to save 12.3k tokens",
	"  ⏸ plan mode on (shift+tab to cycle)   ⚠ switched to Opus 4.8 after a flagged message · /model",
}

// planScreen is the captured plan-mode screen with its footer replaced.
func planScreen(t *testing.T, footer string) *Screen {
	t.Helper()
	sc := manualScreen(t, "plan-mode")
	last := len(sc.Tail) - 1
	if !strings.Contains(sc.Tail[last], "plan mode on") {
		t.Fatalf("fixture's last line is %q", sc.Tail[last])
	}
	tail := slices.Clone(sc.Tail)
	tail[last] = footer
	return &Screen{Source: sc.Source, Tail: tail}
}

// cli#3880: a plan-mode session is locked and says why; nothing reads its
// composer as sendable.
func TestPlanModeIsLockedByName3880(t *testing.T) {
	now := time.Now()
	term := Terminal{Connected: true, Writable: true}
	for _, footer := range planFooters {
		t.Run(footer, func(t *testing.T) {
			sc := planScreen(t, footer)
			obs := Classify(term, sc, now)
			if obs.Status != "locked" || obs.Reason != "plan_mode" || obs.Detail != "" {
				t.Errorf("Classify = %s/%s/%s detail %q, want locked plan_mode", obs.Status, obs.Prompt, obs.Reason, obs.Detail)
			}
			if got, _ := ReadComposerAt(sc, "claude", now); got == ComposerEmpty {
				t.Error("ReadComposerAt = empty, want it held")
			}
		})
	}
	t.Run("with a person's draft", func(t *testing.T) {
		sc := planScreen(t, planFooters[0])
		sc.Draft = "not yet"
		if obs := Classify(term, sc, now); obs.Status != "locked" || obs.Reason != "plan_mode" || obs.Prompt != "not_empty" {
			t.Errorf("Classify = %s/%s/%s, want locked/not_empty/plan_mode", obs.Status, obs.Prompt, obs.Reason)
		}
	})
}

// A turn running in plan mode is busy, as in every other mode. The screen is
// the captured running turn with plan mode's footer under it.
func TestPlanModeRunningTurnIsBusy3880(t *testing.T) {
	base := manualScreen(t, "manual-thinking")
	tail := slices.Clone(base.Tail)
	last := len(tail) - 1
	if !strings.Contains(tail[last], "manual mode on") {
		t.Fatalf("fixture's last line is %q", tail[last])
	}
	tail[last] = "  ⏸ plan mode on (shift+tab to cycle) · esc to interrupt"
	obs := Classify(Terminal{Connected: true, Writable: true}, &Screen{Source: base.Source, Tail: tail}, time.Now())
	if obs.Status != "busy" || obs.Reason != "" {
		t.Errorf("Classify = %s/%s/%s, want busy", obs.Status, obs.Prompt, obs.Reason)
	}
}

// The shape is closed: a near line is not named plan mode.
func TestNearPlanFooterIsNotNamed3880(t *testing.T) {
	now := time.Now()
	quoted := planScreen(t, planFooters[0])
	quoted.Tail = append(slices.Clone(quoted.Tail), "  something else")
	for name, sc := range map[string]*Screen{
		"text after the mode":   planScreen(t, "  ⏸ plan mode on trailing"),
		"mode off":              planScreen(t, "  ⏸ plan mode off"),
		"words before the mode": planScreen(t, "  the ⏸ plan mode on"),
		"another glyph":         planScreen(t, "  ⏵⏵ plan mode off"),
		"a second line below":   quoted,
		"manual mode":           manualScreen(t, "manual-done"),
		"no screen source":      {Tail: planScreen(t, planFooters[0]).Tail},
	} {
		t.Run(name, func(t *testing.T) {
			if obs := Classify(Terminal{Connected: true, Writable: true}, sc, now); obs.Reason == "plan_mode" {
				t.Errorf("Classify = %s/%s/%s, want no plan_mode", obs.Status, obs.Prompt, obs.Reason)
			}
		})
	}
}

// InPlanMode is asked directly by delivery and push, so it proves its own
// input: Claude's screen, read from the screen itself.
func TestInPlanModeNeedsAClaudeScreen3880(t *testing.T) {
	sc := planScreen(t, planFooters[0])
	if !InPlanMode(sc, "claude") {
		t.Fatal("InPlanMode(captured) = false")
	}
	if InPlanMode(sc, "codex") || InPlanMode(&Screen{Tail: sc.Tail}, "claude") {
		t.Error("InPlanMode = true for another family or an unsourced screen")
	}
}
