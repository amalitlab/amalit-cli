package orcaterm

import (
	"slices"
	"testing"
	"time"
)

// cli#3864: a Codex session with no prompt yet draws 17 rows of splash art
// between its header and the composer, more than the idle proof's window, so
// the header that proves a fresh launch was never read. The fixture is Codex
// CLI 0.174.0's screen (testdata/try-hint-3852/codex-fresh.json).
func TestFreshCodexSplashReadsIdle3864(t *testing.T) {
	sc := tryHintScreen(t, "codex-fresh")
	if live, reason := IdleProof(sc.Tail, "codex"); live != Idle || reason != "fresh-launch" {
		t.Errorf("IdleProof = %q %q, want idle fresh-launch", live, reason)
	}
	obs := Classify(Terminal{Connected: true, Writable: true}, sc, time.Now())
	if obs.Status != "idle" || obs.Prompt != "empty" {
		t.Errorf("Classify = %s/%s/%s, want idle/empty", obs.Status, obs.Prompt, obs.Reason)
	}
}

// codexPromptRow is the composer's row in a fixture tail.
func codexPromptRow(t *testing.T, tail []string) int {
	t.Helper()
	at := lastPromptLine(tail)
	if at < 3 {
		t.Fatal("no splash above a composer in the fixture")
	}
	return at
}

// A running turn reads busy wherever it sits around the splash: the art does
// not count against how far up the proof looks for one.
func TestRunningTurnAroundTheCodexSplashReadsBusy3864(t *testing.T) {
	base := tryHintScreen(t, "codex-fresh").Tail
	at := codexPromptRow(t, base)
	const working = "• Working (3s • esc to interrupt)"
	for name, row := range map[string]int{
		"above the header":       0,
		"between path and art":   2,
		"directly above the box": at,
	} {
		t.Run(name, func(t *testing.T) {
			tail := slices.Insert(slices.Clone(base), row, working)
			if live, _ := IdleProof(tail, "codex"); live != Busy {
				t.Errorf("IdleProof = %q, want busy", live)
			}
		})
	}
}

// Each variant changes one thing about the fresh screen, and none is a fresh
// launch any more: art alone, or a header and art quoted in output, proves
// nothing.
func TestNearCodexSplashIsNotIdle3864(t *testing.T) {
	base := tryHintScreen(t, "codex-fresh").Tail
	at := codexPromptRow(t, base)
	art := base[2:at]
	cases := map[string][]string{
		"output above the header":     slices.Insert(slices.Clone(base), 0, "• Here is what a new session shows:"),
		"a quoted, deeper header":     slices.Replace(slices.Clone(base), 0, 1, "    "+squash(base[0])),
		"no header":                   slices.Delete(slices.Clone(base), 0, 1),
		"no path row":                 slices.Delete(slices.Clone(base), 1, 2),
		"prose in place of the path":  slices.Replace(slices.Clone(base), 1, 2, "     and then the art"),
		"text below the art":          slices.Insert(slices.Clone(base), at, "  that was the art"),
		"text inside the art":         slices.Insert(slices.Clone(base), 8, "  ⣿⣿ half way"),
		"art after a finished answer": slices.Concat([]string{"• Printed the logo:"}, art, base[at:]),
	}
	for name, tail := range cases {
		t.Run(name, func(t *testing.T) {
			if live, reason := IdleProof(tail, "codex"); live == Idle {
				t.Errorf("IdleProof = idle %q, want it held", reason)
			}
		})
	}
}

// With no art the splash rule claims nothing: the header is read by the rule
// that read it before.
func TestCodexHeaderWithoutArtIsReadAsBefore3864(t *testing.T) {
	base := tryHintScreen(t, "codex-fresh").Tail
	at := codexPromptRow(t, base)
	tail := slices.Concat(base[:2], base[at:])
	if live, reason := IdleProof(tail, "codex"); live != Idle || reason != "completed-turn" {
		t.Errorf("IdleProof = %q %q, want idle completed-turn", live, reason)
	}
}

// The splash reading is Codex's alone.
func TestCodexSplashDoesNotProveAClaudeScreen3864(t *testing.T) {
	base := tryHintScreen(t, "codex-fresh").Tail
	at := codexPromptRow(t, base)
	tail := slices.Concat(base[:at], []string{"──────────", "❯", "──────────", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"})
	if live, _ := IdleProof(tail, "claude"); live == Idle {
		t.Error("IdleProof = idle for claude, want it unproven")
	}
}
