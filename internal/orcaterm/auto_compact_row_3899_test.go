package orcaterm

import (
	"strings"
	"testing"

	ts "github.com/hadron-memory/hadron-cli/internal/terminalstatus"
)

// cli#3899: Claude Code draws "N% until auto-compact" right-aligned on the row
// above the composer when the context is nearly full. It is chrome: an idle
// worker under it reads idle, and it is never proof of idleness on its own.

const turnDone3899 = "✻ Sautéed for 2s · done 8:22 PM · 4 shells, 1 monitor still running"

func compactRow3899(pct string, aligned bool) string {
	if aligned {
		return strings.Repeat(" ", 66) + pct + " until auto-compact"
	}
	return "  " + pct + " until auto-compact"
}

func compactScreen3899(rows ...string) *Screen {
	return fix(append(rows, rule, "❯ ", rule, "  ⏵⏵ bypass permissions on · 4 shells, 1 monitor · ↓ to manage"))
}

func TestAutoCompactRowAboveAnEmptyComposerReadsIdle3899(t *testing.T) {
	for _, pct := range []string{"0%", "1%", "12%", "99%", "100%"} {
		for _, aligned := range []bool{true, false} {
			name := pct + map[bool]string{true: " right-aligned", false: " not aligned"}[aligned]
			t.Run(name, func(t *testing.T) {
				sc := compactScreen3899(turnDone3899, compactRow3899(pct, aligned))
				if live, reason := IdleProof(sc.Tail, "claude"); live != Idle {
					t.Fatalf("IdleProof = %s/%s, want idle", live, reason)
				}
				got := Classify(agent("claude"), sc, now)
				if got.Status != ts.Idle || got.Prompt != ts.PromptEmpty {
					t.Fatalf("got %s/%s/%q, want idle/empty", got.Status, got.Prompt, got.Reason)
				}
			})
		}
	}
}

// The row is chrome, never evidence: with no completed turn above it the screen
// still holds, and a running turn is still busy.
func TestAutoCompactRowIsNeverProofOfIdleness3899(t *testing.T) {
	sc := compactScreen3899(compactRow3899("1%", true))
	if live, _ := IdleProof(sc.Tail, "claude"); live == Idle {
		t.Fatal("the row alone must not read idle")
	}
	if got := Classify(agent("claude"), sc, now); got.Status == ts.Idle {
		t.Fatalf("got %s, want a hold", got.Status)
	}
	busy := compactScreen3899("✻ Working… (12s · esc to interrupt)", compactRow3899("1%", true))
	if got := Classify(agent("claude"), busy, now); got.Status != ts.Busy {
		t.Fatalf("a running turn is %s, want busy", got.Status)
	}
}

// Only the exact row, directly above the composer: a lookalike, a second row
// or one separated from the composer by other output is judged like any line.
func TestAutoCompactRowOnlySkipsTheExactRowAboveTheComposer3899(t *testing.T) {
	for name, rows := range map[string][]string{
		"other wording":     {turnDone3899, "  1% until auto-compacting"},
		"no percentage":     {turnDone3899, "  until auto-compact"},
		"over 100%":         {turnDone3899, "  1000% until auto-compact"},
		"101%":              {turnDone3899, compactRow3899("101%", true)},
		"999%":              {turnDone3899, compactRow3899("999%", false)},
		"leading zero":      {turnDone3899, compactRow3899("01%", true)},
		"words before it":   {turnDone3899, "  context 1% until auto-compact"},
		"not the row above": {turnDone3899, compactRow3899("1%", true), "  some unknown output row"},
	} {
		t.Run(name, func(t *testing.T) {
			sc := compactScreen3899(rows...)
			if live, _ := IdleProof(sc.Tail, "claude"); live == Idle {
				t.Fatal("must not read idle")
			}
		})
	}
}

// Adjacency is read on the screen's own rows: a blank row between the hint and
// the composer means it is not the row directly above it.
func TestAutoCompactRowMustBeDirectlyAboveTheComposer3899(t *testing.T) {
	sc := fix([]string{turnDone3899, compactRow3899("1%", true), "", rule, "❯ ", rule, "  ⏵⏵ bypass permissions on"})
	if live, _ := IdleProof(sc.Tail, "claude"); live == Idle {
		t.Fatal("a hint with a blank row before the composer must not read idle")
	}
}

func TestAutoCompactRowIsClaudeOnly3899(t *testing.T) {
	sc := fix([]string{"  Worked for 1m 34s • 4:24 AM", compactRow3899("1%", true), "› Ask Codex to do anything", "  GPT-6.1 Terra medium · ~/work/repo · Session title"})
	if live, _ := IdleProof(sc.Tail, "codex"); live == Idle {
		t.Fatal("a codex screen must not use the claude row")
	}
}
