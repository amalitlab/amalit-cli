package orcaterm

import (
	"strings"
	"testing"

	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// cli#3947: empty-prompt screens whose row near the prompt, or whose footer,
// is not a prompt row. Each screen below is a capture attached to the issue
// (worker turn text replaced by […]); the rows near the prompt and the footer
// are as drawn. Only rows with a full screen are built: every other row keeps
// reading unrecognized.

var (
	pad3947    = strings.Repeat(" ", 64)
	foot3947   = "  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	tip3947    = "  ⎿  Tip: Use /btw to ask a side question without interrupting Claude"
	hook3947   = pad3947 + "stop hook problem · ctrl+o to see"
	remote3947 = pad3947 + "control this session from your phone · /remote-control"
	auto3947   = "∷ Auto now compacts near 400k tokens · /autocompact 1m to opt out"
	done3947   = "✻ Crunched for 10m 36s · done 12:23 PM"
)

func box3947(footer ...string) []string {
	return append([]string{rule, "❯", rule}, footer...)
}

func screen3947(rows ...string) *Screen { return fix(rows) }

func readsAs3947(t *testing.T, sc *Screen, status ts.Status) Observation {
	t.Helper()
	got := Classify(agent("claude"), sc, now)
	if got.Status != status {
		t.Fatalf("Classify = %s/%s/%q, want %s", got.Status, got.Prompt, got.Reason, status)
	}
	return got
}

// Table rows 1 and 2: a tip or a left-over hook notice under a RUNNING spinner
// is busy, as today.
func TestNoticeUnderRunningSpinnerStaysBusy3947(t *testing.T) {
	tipRun := screen3947(append([]string{"✽ Baking… (50s · ↓ 4.4k tokens)", tip3947}, box3947(foot3947+" · esc to interrupt")...)...)
	hookRun := screen3947(append([]string{"● Running 1 shell command…", "✻ Transfiguring… (1m 11s · ↓ 4.2k tokens · thought for 2s)", tip3947, hook3947}, box3947(foot3947+" · esc to interrupt")...)...)
	for name, sc := range map[string]*Screen{"tip": tipRun, "stop hook problem": hookRun} {
		t.Run(name, func(t *testing.T) {
			readsAs3947(t, sc, ts.Busy)
		})
	}
}

// Table row 3: the scrolled-up view draws "N new message (ctrl+end) ↓" over the
// newest output row, so the newest turn is hidden. Fail closed, for both
// captured screens: the second one adds a right-aligned "new task? /clear to
// save …" row, whose text is an idle marker, and used to read idle.
func TestScrolledUpPillFailsClosed3947(t *testing.T) {
	pill1 := screen3947(append([]string{
		"    haven't raised that yet.",
		"✻ Sautéed for 35s · done 11:18 AM",
		"❯ [hadron chat] 1 for Piper · #203579 Hugo: @Piper […]",
		"  team hosts orca1, team2 and m1 […]",
		"● This is #203579 again, and I already a 1 new message (ctrl+end) ↓ uestion QZQ is open with Holger, so I'm",
	}, box3947("  ⏵⏵ bypass permissions on (shift+tab to cycle)")...)...)
	pill2 := screen3947(append([]string{
		"✻ Sautéed for 35s · done 11:18 AM",
		"❯ [hadron chat] 1 for Piper · #203579 […]",
		"● This is #203579 again, and I already a 1 new message (ctrl+end) ↓ […]",
		pad3947 + "new task? /clear to save 119.7k tokens",
	}, box3947(foot3947)...)...)
	for name, sc := range map[string]*Screen{"pill": pill1, "pill with the clear hint": pill2} {
		t.Run(name, func(t *testing.T) {
			if live, reason := IdleProof(sc.Tail, "claude"); live == Idle {
				t.Fatalf("IdleProof = idle/%s: the newest turn is hidden", reason)
			}
			got := readsAs3947(t, sc, ts.Locked)
			if got.Reason != ts.Unrecognized {
				t.Fatalf("reason %q, want %q", got.Reason, ts.Unrecognized)
			}
		})
	}
}

// Table rows: the remote-control upsell and the auto-compact notice are chrome
// over a completed turn, in either order and together; they are never the
// completed turn.
func TestUpsellAndCompactNoticeAboveAnEmptyComposerReadIdle3947(t *testing.T) {
	for name, rows := range map[string][]string{
		"remote-control hint":        {done3947, remote3947},
		"auto-compact notice":        {"✻ Worked for 10s · done 1:15 PM", auto3947},
		"notice then remote-control": {done3947, auto3947, remote3947},
		"remote-control then notice": {done3947, remote3947, auto3947},
	} {
		t.Run(name, func(t *testing.T) {
			sc := screen3947(append(rows, box3947(foot3947)...)...)
			if live, reason := IdleProof(sc.Tail, "claude"); live != Idle {
				t.Fatalf("IdleProof = %s/%s, want idle", live, reason)
			}
			got := readsAs3947(t, sc, ts.Idle)
			if got.Prompt != ts.PromptEmpty {
				t.Fatalf("prompt %q, want empty", got.Prompt)
			}
		})
	}
}

// The rows are chrome only: with no completed turn above them the screen still
// holds, a running turn is still busy, and only the exact rows directly above
// the composer count.
func TestUpsellAndCompactNoticeAreNeverEvidence3947(t *testing.T) {
	for name, rows := range map[string][]string{
		"remote-control alone":       {remote3947},
		"notice alone":               {auto3947},
		"both, no completed turn":    {auto3947, remote3947},
		"hint is not directly above": {done3947, remote3947, "  some other output row"},
		"other wording":              {done3947, pad3947 + "control this session from your phone · /remote-controls"},
		"other notice wording":       {done3947, "∷ Auto now compacts near lots of tokens · /autocompact 1m to opt out"},
	} {
		t.Run(name, func(t *testing.T) {
			sc := screen3947(append(rows, box3947(foot3947)...)...)
			if live, reason := IdleProof(sc.Tail, "claude"); live == Idle {
				t.Fatalf("IdleProof = idle/%s, want a hold", reason)
			}
		})
	}
	busy := screen3947(append([]string{"✻ Working… (12s · esc to interrupt)", remote3947}, box3947(foot3947)...)...)
	readsAs3947(t, busy, ts.Busy)
}

// A menu or a question over the same footer and chrome stays locked.
func TestMenuAndQuestionOverTheSameChromeStayLocked3947(t *testing.T) {
	for name, chrome := range map[string][]string{
		"remote-control hint": {done3947, remote3947},
		"auto-compact notice": {done3947, auto3947},
		"plain":               {done3947},
	} {
		t.Run(name, func(t *testing.T) {
			menu := append(append([]string{}, chrome...), "Do you want to proceed?", "❯ 1. Yes", "  2. No", rule, "  Esc to cancel")
			got := readsAs3947(t, screen3947(menu...), ts.Locked)
			if got.Prompt != ts.PromptMenu {
				t.Fatalf("prompt %q, want menu", got.Prompt)
			}
		})
	}
}

// Hugo's 14:14Z capture: a subagent still runs, and the row above the prompt is
// "Waiting for …", not a completion line. The right-aligned update banner is
// chrome over a completion line only, so it must not make this screen idle.
func TestWaitingForBackgroundAgentIsNotIdle3947(t *testing.T) {
	sc := screen3947(
		"✻ Waiting for 1 background agent to finish",
		pad3947+"✔ Update installed · /restart to apply",
		rule, "❯", rule,
		"  ⏵⏵ bypass permissions on (shift+tab to cycle) · ↓ to manage",
		"  ● main",
		"  ◯ general-purpose  […]                                                                    4m 34s · ↓ 107.7k tokens",
	)
	if live, reason := IdleProof(sc.Tail, "claude"); live == Idle {
		t.Fatalf("IdleProof = idle/%s: a subagent is still running", reason)
	}
	if got := Classify(agent("claude"), sc, now); got.Status == ts.Idle {
		t.Fatalf("Classify = idle, want a hold")
	}
	// The banner over a real completion line is chrome and reads idle.
	ok := screen3947(append([]string{done3947, pad3947 + "✔ Update installed · /restart to apply"}, box3947(foot3947)...)...)
	readsAs3947(t, ok, ts.Idle)
}

// The chrome is the UNBROKEN run of rows right above the box: a blank row
// between a chrome row and the box ends the run, so that chrome is no longer
// skipped and the screen is judged like any other (LOCAL F2, BLIND F1). Also the
// "Restart to update" wording of the banner, over a completion line, and a bare
// banner with no completion line above the box (LOCAL F3, BLIND F2). The banner
// itself is not in the blank-row cases: its text is also an unanchored idle
// marker, so a banner behind a blank row still reads idle (a separate, older
// reading, filed as its own issue).
func TestChromeMustBeContiguousWithTheBox3947(t *testing.T) {
	for name, rows := range map[string][]string{
		"remote-control hint, blank row": {done3947, remote3947, ""},
		"auto-compact notice, blank row": {done3947, auto3947, ""},
		"chrome, blank row, chrome":      {done3947, remote3947, "", auto3947},
		"bare banner, no completion":     {pad3947 + "✔ Update installed · /restart to apply"},
	} {
		t.Run(name, func(t *testing.T) {
			sc := screen3947(append(rows, box3947(foot3947)...)...)
			if live, reason := IdleProof(sc.Tail, "claude"); live == Idle {
				t.Fatalf("IdleProof = idle/%s, want a hold", reason)
			}
		})
	}
	restart := screen3947(append([]string{done3947, pad3947 + "✔ Update installed · Restart to update"}, box3947(foot3947)...)...)
	readsAs3947(t, restart, ts.Idle)
}
