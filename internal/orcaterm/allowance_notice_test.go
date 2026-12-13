package orcaterm

import (
	"testing"

	ts "github.com/hadron-memory/hadron-cli/internal/terminalstatus"
)

// cli#3767: Codex draws a low-allowance notice on the line above the `›` prompt
// once the weekly allowance runs low. It is chrome, not a question the agent is
// waiting on, so an idle Codex terminal under it must read idle (not locked).
// The screen is sanitized from Caspian's 8 live captures (path and title replaced).

const codexAllowanceNoticeLine = "⚠ Heads up, you have less than 25% of your weekly limit left. Run /status for a breakdown."

func codexAllowanceScreen(notice ...string) []string {
	tail := []string{"  Worked for 1m 34s • 4:24 AM"}
	tail = append(tail, notice...)
	return append(tail,
		"› Ask Codex to do anything",
		"  GPT-6.1 Terra medium · ~/work/repo · Session title",
		"  ← for agents · ? for shortcuts                                        ⚠ 3 warnings · f2 to view",
	)
}

func TestCodexLowAllowanceNoticeReadsIdle(t *testing.T) {
	sc := fix(codexAllowanceScreen(codexAllowanceNoticeLine))
	if live, reason := IdleProof(sc.Tail, "codex"); live != Idle {
		t.Fatalf("IdleProof = %s/%s, want idle", live, reason)
	}
	got := Classify(agent("codex"), sc, now)
	if got.Status != ts.Idle || got.Prompt != ts.PromptEmpty {
		t.Fatalf("got %s/%s/%q, want idle/empty", got.Status, got.Prompt, got.Reason)
	}
}

// The match is closed and Codex-only: other wording, another family, or no
// completed turn above it does not lift the screen.
func TestCodexLowAllowanceNoticeStaysClosed(t *testing.T) {
	for _, other := range []string{
		"⚠ Heads up, you have less than 25% of your weekly limit left.",
		"⚠ Heads up, you have less than 25% of your weekly limit left. Run /status for a breakdown. Extra",
		"⚠ Something else entirely",
		"Heads up, you have less than 25% of your weekly limit left. Run /status for a breakdown.",
	} {
		if live, _ := IdleProof(codexAllowanceScreen(other), "codex"); live == Idle {
			t.Errorf("%q was skipped as chrome", other)
		}
	}
	if live, _ := IdleProof(codexAllowanceScreen(codexAllowanceNoticeLine), "claude"); live == Idle {
		t.Error("the Codex notice changed a Claude read")
	}
	alone := []string{codexAllowanceNoticeLine, "› Ask Codex to do anything", "  ? for shortcuts"}
	if live, _ := IdleProof(alone, "codex"); live == Idle {
		t.Error("a notice with no completed turn read idle")
	}
}

// A reached-limit screen is still rate_limited, a draft or a running turn still
// holds, with the notice up.
func TestCodexLowAllowanceNoticeKeepsOtherReads(t *testing.T) {
	limited := append(codexAllowanceScreen(codexAllowanceNoticeLine), "■ You've hit your usage limit. 429 Usage limit reached for 5 hour. Your limit will reset at 2099-01-01 00:00:00")
	if got := Classify(agent("codex"), fix(limited), now); got.Status != ts.Locked || got.Reason != ts.RateLimited {
		t.Errorf("a reached-limit screen read %s/%s, want locked/rate_limited", got.Status, got.Reason)
	}
	draft := &Screen{Source: "screen", Tail: codexAllowanceScreen(codexAllowanceNoticeLine), Draft: "half a thought"}
	if got := Classify(agent("codex"), draft, now); got.Status == ts.Idle || got.Prompt != ts.PromptNotEmpty {
		t.Errorf("a draft under the notice read %s/%s, want a held not-empty prompt", got.Status, got.Prompt)
	}
	busy := append([]string{"  • Working (6s • esc to interrupt)"}, codexAllowanceScreen(codexAllowanceNoticeLine)...)
	if got := Classify(agent("codex"), fix(busy), now); got.Status != ts.Busy {
		t.Errorf("a running turn under the notice read %s", got.Status)
	}
}

// Review fix (#3770): the notice is chrome only as the row directly above the
// Codex prompt. The same text anywhere else is judged like any line, so it
// cannot be stripped to expose an older marker as idle proof.
func TestCodexLowAllowanceNoticeOnlyDirectlyAbovePrompt(t *testing.T) {
	n := codexAllowanceNoticeLine
	prompt, footer, mark := "› Ask Codex to do anything", "  ? for shortcuts", "  Worked for 1m 34s • 4:24 AM"
	for name, tail := range map[string][]string{
		"duplicated above prompt":  {mark, n, n, prompt, footer},
		"in agent output":          {mark, "some output", n, "more output", prompt, footer},
		"followed by other chrome": {mark, n, "permissions: on", prompt, footer},
		// Unrecognized text on one side only (cli#3773).
		"text only between marker and notice": {mark, "some output", n, prompt, footer},
		"text only below the notice":          {mark, n, "some output", prompt, footer},
	} {
		if live, _ := IdleProof(tail, "codex"); live == Idle {
			t.Errorf("%s: the notice was skipped and an older marker read idle", name)
		}
	}
	if live, _ := IdleProof([]string{mark, n, prompt, footer}, "codex"); live != Idle {
		t.Error("the documented position stopped reading idle")
	}
}

// A Claude screen that proves idle on its own stops reading idle when the Codex
// notice is inserted: the line is ordinary, unrecognized content for Claude, so
// the family guard is what keeps it from being skipped.
func TestCodexLowAllowanceNoticeLeavesAClaudeReadAlone(t *testing.T) {
	base := []string{"✻ Cooked for 2m 21s · done 7:02 PM", rule, "❯ ", rule, claudeHint}
	with := append([]string{base[0], codexAllowanceNoticeLine}, base[1:]...)
	wantLive, wantReason := IdleProof(base, "claude")
	if wantLive != Idle {
		t.Fatalf("the Claude fixture reads %s/%s, want idle", wantLive, wantReason)
	}
	gotLive, gotReason := IdleProof(with, "claude")
	if gotLive != Unknown || gotReason != "unrecognized-chrome" {
		t.Errorf("the Codex notice on a Claude screen read %s/%s, want unknown/unrecognized-chrome", gotLive, gotReason)
	}
}

// Review fix (#3770, LOCAL P2): adjacency is judged on the screen's own rows,
// not on the window after blank rows are dropped. A blank row between the notice
// and the prompt means the notice is not the row directly above it.
func TestCodexLowAllowanceNoticeNeedsNoBlankGap(t *testing.T) {
	n := codexAllowanceNoticeLine
	gap := []string{"  Worked for 1m 34s • 4:24 AM", n, "", "› Ask Codex to do anything", "  ? for shortcuts"}
	if live, _ := IdleProof(gap, "codex"); live == Idle {
		t.Error("a notice separated from the prompt by a blank row was skipped")
	}
	if got := Classify(agent("codex"), fix(gap), now); got.Status == ts.Idle {
		t.Errorf("Classify read a blank-gapped notice as %s/%s", got.Status, got.Prompt)
	}
}

// cli#3773: an open numbered menu stays locked with the notice up. The menu is
// the Codex model-menu capture, with the notice inserted above the menu.
func TestCodexLowAllowanceNoticeKeepsAnOpenMenuLocked(t *testing.T) {
	sc := scratchScreen(t, "x24-model-menu")
	var tail []string
	for _, l := range sc.Tail {
		if l == "  Select Model and Effort" {
			tail = append(tail, codexAllowanceNoticeLine)
		}
		tail = append(tail, l)
	}
	got := Classify(agent("codex"), &Screen{Source: sc.Source, Tail: tail, Draft: sc.Draft}, now)
	if got.Status != ts.Locked || got.Prompt != ts.PromptMenu {
		t.Errorf("a menu under the notice read %s/%s, want locked/menu", got.Status, got.Prompt)
	}
}
