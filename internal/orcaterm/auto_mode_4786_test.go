package orcaterm

import (
	"strings"
	"testing"

	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// cli#4786: Claude Code's auto mode draws `⏵⏵ auto mode on (shift+tab to cycle)` where the fleet's other workers show `bypass
// permissions on`. The footer is recognised as a footer, exactly as `bypass permissions on` is, and is never what makes a screen
// idle: the empty prompt, no menu and no running turn still decide. Each row is the class the classifier gives today.
func TestAutoModeFooterIsAFooterNotAProofOfIdle4786(t *testing.T) {
	const auto = "  ⏵⏵ auto mode on (shift+tab to cycle)"
	const bypass = "  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	menu := []string{"Do you want to proceed?", "❯ 1. Yes", "  2. No, and tell Claude what to do differently (esc)"}
	for name, c := range map[string]struct {
		tail   []string
		status ts.Status
		prompt ts.Prompt
		reason ts.Reason
	}{
		"idle, empty prompt":                  {[]string{"⏺ Done.", rule, "❯ ", rule, auto}, ts.Idle, ts.PromptEmpty, ""},
		"idle, with a PR badge":               {[]string{"⏺ Done.", rule, "❯ ", rule, auto + " · PR #1"}, ts.Idle, ts.PromptEmpty, ""},
		"a permission menu":                   {append(append([]string{}, menu...), auto), ts.Locked, ts.PromptMenu, ts.MenuOrQuestion},
		"a menu inside the box":               {[]string{"⏺ Done.", rule, "❯ 1. Yes", "  2. No", rule, auto}, ts.Locked, ts.PromptMenu, ts.MenuOrQuestion},
		"text typed at the prompt":            {[]string{"⏺ Done.", rule, "❯ half typed", rule, auto}, ts.Locked, ts.PromptNotEmpty, ts.Unrecognized},
		"the agent working (interrupt hint)":  {[]string{"✻ Thinking… (12s · esc to interrupt)", rule, "❯ ", rule, auto}, ts.Busy, ts.PromptEmpty, ""},
		"the footer cut off":                  {[]string{"⏺ Done.", rule, "❯ ", rule, "  ⏵⏵ auto mode on (shift+ta"}, ts.Locked, ts.PromptUnknown, ts.Unrecognized},
		"the footer cut to the mode":          {[]string{"⏺ Done.", rule, "❯ ", rule, "  ⏵⏵ auto m"}, ts.Locked, ts.PromptUnknown, ts.Unrecognized},
		"a mode the classifier does not know": {[]string{"⏺ Done.", rule, "❯ ", rule, "  ⏵⏵ some new mode (shift+tab to cycle)"}, ts.Locked, ts.PromptUnknown, ts.Unrecognized},
		"no footer at all":                    {[]string{"⏺ Done.", rule, "❯ ", rule}, ts.Locked, ts.PromptUnknown, ts.Unrecognized},
		"plan mode":                           {[]string{"⏺ Done.", rule, "❯ ", rule, "  ⏸ plan mode on (shift+tab to cycle)"}, ts.Locked, ts.PromptUnknown, ts.PlanMode},
		// `accept edits on` is read by the generic mode-footer rule, as today: pinned so a change to it is seen.
		"accept edits (as today)":    {[]string{"⏺ Done.", rule, "❯ ", rule, "  ⏵⏵ accept edits on (shift+tab to cycle)"}, ts.Idle, ts.PromptEmpty, ""},
		"bypass permissions, idle":   {[]string{"⏺ Done.", rule, "❯ ", rule, bypass}, ts.Idle, ts.PromptEmpty, ""},
		"bypass permissions, a menu": {append(append([]string{}, menu...), bypass), ts.Locked, ts.PromptMenu, ts.MenuOrQuestion},
	} {
		t.Run(name, func(t *testing.T) {
			got := Classify(agent("claude"), fix(c.tail), now)
			if got.Status != c.status || got.Prompt != c.prompt || got.Reason != c.reason {
				t.Fatalf("got %s/%s/%q, want %s/%s/%q", got.Status, got.Prompt, got.Reason, c.status, c.prompt, c.reason)
			}
		})
	}
}

// cli#4786 condition 4: where the line it could not read is, never what it says. A line holding a secret-looking string is not in
// the place text.
func TestUnmatchedWhereNamesTheLineNotItsText4786(t *testing.T) {
	const secret = "sk-ant-SECRET-0123456789abcdef"
	below := []string{"⏺ Done.", rule, "❯ ", rule, "  ⏵⏵ auto mode on (shift+tab to cycle)", "  " + secret + " odd line"}
	if got, want := UnmatchedWhere(below, "claude"), "below_composer, row 1 from the bottom, 39 characters"; got != want {
		t.Errorf("below the box: %q, want %q", got, want)
	}
	above := []string{"⏺ Done.", "  " + secret + " odd line", rule, "❯ ", rule, "  ⏵⏵ auto mode on (shift+tab to cycle)"}
	if got := UnmatchedWhere(above, "claude"); got != "above_composer, row 5 from the bottom, 39 characters" {
		t.Errorf("above the box: %q", got)
	}
	for name, tail := range map[string][]string{"below": below, "above": above} {
		if w := UnmatchedWhere(tail, "claude"); strings.Contains(w, secret) || strings.Contains(w, "odd") || strings.Contains(w, "sk-") {
			t.Errorf("%s: the place carries screen text: %q", name, w)
		}
	}
	// A long line is measured whole, not as clipped for the local record.
	long := []string{"⏺ Done.", rule, "❯ ", rule, claudeHint, "  " + strings.Repeat("x", 200)}
	if got := UnmatchedWhere(long, "claude"); got != "below_composer, row 1 from the bottom, 200 characters" {
		t.Errorf("a long line: %q", got)
	}
	// A text that appears twice: the place is the line UnmatchedLine chose (the first odd one under the box), not a later twin.
	twin := []string{"⏺ Done.", rule, "❯ ", rule, claudeHint, "  odd row", "  odd row"}
	if got := UnmatchedWhere(twin, "claude"); got != "below_composer, row 2 from the bottom, 7 characters" {
		t.Errorf("a repeated line: %q", got)
	}
	// Above the box the lowest twin is the one the idle proof judged.
	twinAbove := []string{"  odd chrome", "  odd chrome", rule, "❯ ", rule, claudeHint}
	if at, line := unmatchedIndex(twinAbove, "claude"); at != 1 || line != "odd chrome" {
		t.Errorf("above the box, a repeated line: index %d, want the lower one", at)
	}
	// Inside the box and with no box at all: the place is above_composer, or none when nothing is placed.
	if got := UnmatchedWhere([]string{"⏺ Done.", "  some line"}, "claude"); got != "" {
		t.Errorf("no composer box places nothing: %q", got)
	}
	// No line stands out on a screen that reads idle.
	if got := UnmatchedWhere([]string{"⏺ Done.", rule, "❯ ", rule, claudeHint}, "claude"); got != "" {
		t.Errorf("an idle screen names no line: %q", got)
	}
}
