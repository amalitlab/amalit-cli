package orcaterm

import (
	"strings"
	"testing"

	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// cli#3992: once Codex's weekly limit runs below a threshold it draws a second
// warning shape on the row above the `›` prompt: "⚠ weekly limit: NN% left · /status".
// Only the "Heads up" shape was known (cli#3767), so an idle, empty prompt read
// `locked (unrecognized)` and the poller held every wake.
//
// The screens below are derived from the existing Codex idle capture in
// allowance_notice_test.go (codexAllowanceScreen) with the issue's line in place of
// the "Heads up" line; the issue carries only that line, not a full decoded screen.

const codexWeeklyLimitLine = "⚠ weekly limit: 12% left · /status"

func TestCodexWeeklyLimitLineReadsIdle(t *testing.T) {
	for _, pct := range []string{"1", "12", "100"} {
		line := "⚠ weekly limit: " + pct + "% left · /status"
		sc := fix(codexAllowanceScreen(line))
		if live, reason := IdleProof(sc.Tail, "codex"); live != Idle {
			t.Errorf("%s: IdleProof = %s/%s, want idle", line, live, reason)
		}
		got := Classify(agent("codex"), sc, now)
		if got.Status != ts.Idle || got.Prompt != ts.PromptEmpty {
			t.Errorf("%s: got %s/%s/%q, want idle/empty", line, got.Status, got.Prompt, got.Reason)
		}
	}
}

// The terminal may hand the line back with other whitespace runs; the notice is
// matched on the squashed row, as the "Heads up" shape is.
func TestCodexWeeklyLimitLineSurvivesWhitespaceRuns(t *testing.T) {
	line := "  ⚠  weekly limit: 12%   left  ·  /status  "
	if live, reason := IdleProof(codexAllowanceScreen(line), "codex"); live != Idle {
		t.Errorf("IdleProof = %s/%s, want idle", live, reason)
	}
}

// The shape is closed: another window, another wording, a missing number or any
// extra text stays unrecognized and holds the wake.
func TestCodexWeeklyLimitLineStaysClosed(t *testing.T) {
	for _, other := range []string{
		"⚠ 5h limit: 12% left · /status",
		"⚠ monthly limit: 12% left · /status",
		"⚠ weekly limit: left · /status",
		"⚠ weekly limit: 12 left · /status",
		"⚠ weekly limit: 1200% left · /status",
		"⚠ weekly limit: 12% left",
		"⚠ weekly limit: 12% left · /status now",
		"⚠ weekly limit: 12% left · /usage",
		"⚠ weekly limit: 12% left - /status",
		"weekly limit: 12% left · /status",
		"! weekly limit: 12% left · /status",
		"⚠ Weekly limit: 12% left · /status",
		"⚠ weekly limit: -3% left · /status",
		"⚠ something else entirely",
	} {
		sc := fix(codexAllowanceScreen(other))
		if live, _ := IdleProof(sc.Tail, "codex"); live == Idle {
			t.Errorf("%q was skipped as chrome", other)
		}
		if got := Classify(agent("codex"), sc, now); got.Status == ts.Idle {
			t.Errorf("%q: Classify read idle", other)
		}
	}
}

// Chrome only as the row directly above the Codex prompt, with no unrecognized text
// beside it: the same text anywhere else is judged like any line.
func TestCodexWeeklyLimitLineOnlyDirectlyAbovePrompt(t *testing.T) {
	n := codexWeeklyLimitLine
	prompt, footer, mark := "› Ask Codex to do anything", "  ? for shortcuts", "  Worked for 1m 34s • 4:24 AM"
	for name, tail := range map[string][]string{
		"duplicated above prompt":             {mark, n, n, prompt, footer},
		"in agent output":                     {mark, "some output", n, "more output", prompt, footer},
		"followed by other chrome":            {mark, n, "permissions: on", prompt, footer},
		"text only between marker and notice": {mark, "some output", n, prompt, footer},
		"text only below the notice":          {mark, n, "some output", prompt, footer},
		"mixed with the Heads up shape":       {mark, n, codexAllowanceNoticeLine, prompt, footer},
		"blank row before the prompt":         {mark, n, "", prompt, footer},
	} {
		if live, _ := IdleProof(tail, "codex"); live == Idle {
			t.Errorf("%s: the line was skipped and an older marker read idle", name)
		}
		if got := Classify(agent("codex"), fix(tail), now); got.Status == ts.Idle {
			t.Errorf("%s: Classify read %s/%s", name, got.Status, got.Prompt)
		}
	}
	if live, _ := IdleProof([]string{mark, n, prompt, footer}, "codex"); live != Idle {
		t.Error("the documented position stopped reading idle")
	}
	alone := []string{n, prompt, footer}
	if live, _ := IdleProof(alone, "codex"); live == Idle {
		t.Error("the line with no completed turn read idle")
	}
}

// Codex only: on a Claude screen the line is ordinary, unrecognized content.
func TestCodexWeeklyLimitLineLeavesAClaudeReadAlone(t *testing.T) {
	base := []string{"✻ Cooked for 2m 21s · done 7:02 PM", rule, "❯ ", rule, claudeHint}
	with := append([]string{base[0], codexWeeklyLimitLine}, base[1:]...)
	if live, reason := IdleProof(base, "claude"); live != Idle {
		t.Fatalf("the Claude fixture reads %s/%s, want idle", live, reason)
	}
	if live, reason := IdleProof(with, "claude"); live != Unknown || reason != "unrecognized-chrome" {
		t.Errorf("the Codex line on a Claude screen read %s/%s, want unknown/unrecognized-chrome", live, reason)
	}
}

// Every other read still holds with the line up.
func TestCodexWeeklyLimitLineKeepsOtherReads(t *testing.T) {
	limited := append(codexAllowanceScreen(codexWeeklyLimitLine), "■ You've hit your usage limit. 429 Usage limit reached for 5 hour. Your limit will reset at 2099-01-01 00:00:00")
	if got := Classify(agent("codex"), fix(limited), now); got.Status != ts.Locked || got.Reason != ts.RateLimited {
		t.Errorf("a reached-limit screen read %s/%s, want locked/rate_limited", got.Status, got.Reason)
	}
	draft := &Screen{Source: "screen", Tail: codexAllowanceScreen(codexWeeklyLimitLine), Draft: "half a thought"}
	if got := Classify(agent("codex"), draft, now); got.Status == ts.Idle || got.Prompt != ts.PromptNotEmpty {
		t.Errorf("a draft under the line read %s/%s, want a held not-empty prompt", got.Status, got.Prompt)
	}
	busy := append([]string{"  • Working (6s • esc to interrupt)"}, codexAllowanceScreen(codexWeeklyLimitLine)...)
	if got := Classify(agent("codex"), fix(busy), now); got.Status != ts.Busy {
		t.Errorf("a running turn under the line read %s", got.Status)
	}
	sc := scratchScreen(t, "x24-model-menu")
	var tail []string
	for _, l := range sc.Tail {
		if l == "  Select Model and Effort" {
			tail = append(tail, codexWeeklyLimitLine)
		}
		tail = append(tail, l)
	}
	if got := Classify(agent("codex"), &Screen{Source: sc.Source, Tail: tail, Draft: sc.Draft}, now); got.Status != ts.Locked || got.Prompt != ts.PromptMenu {
		t.Errorf("a menu under the line read %s/%s, want locked/menu", got.Status, got.Prompt)
	}
}

// The unknown line that is not the issue's shape still holds the wake, with the
// reason the poller shows, so the fix cannot have widened the hold into a pass.
func TestCodexUnknownWarningRowStillHolds(t *testing.T) {
	got := Classify(agent("codex"), fix(codexAllowanceScreen("⚠ some new warning Codex has not shown before")), now)
	if got.Status == ts.Idle {
		t.Fatalf("an unknown warning row read %s/%s, want a hold", got.Status, got.Reason)
	}
	if !strings.Contains(string(got.Reason), "unrecognized") {
		t.Errorf("an unknown warning row read reason %q, want the unrecognized hold", got.Reason)
	}
}
