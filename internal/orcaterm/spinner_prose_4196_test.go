package orcaterm

import (
	"slices"
	"testing"
)

// cli#4196: spinnerTimer read ordinary reply prose as a running spinner when a
// row held "(" + digit and a digit + "s" anywhere, unrelated to each other.
// The half that matters most: every real running-turn row must still read busy,
// because a running turn read as idle lets delivery type into a working agent.

// proseRows are rows that must not read as a running timer. The first two are
// quoted from the issue. The third is captured: a wrapped prose line from a
// Claude worker's screen on orca1 (Hugo's scan of 150 live screens, cli#4228
// item 3), with "(3b and 3c)" for the paren-digit half and "9 s" in "#7099
// stays" for the digit-and-s half; it is red on the old match. The scanner
// passed it through squash, so the original screen's whitespace is not
// preserved.
var proseRows = map[string]string{
	"31 passed, 1 skipped": "  - Branch: CI is green (31 passed, 1 skipped). The branch is not behind main, and its head is the one reviewed.",
	"(1472 s) prose":       "  - The replay took (1472 s) end to end on the shared host.",
	"(3b and 3c)":          "logan/7099-otel-3a branch. #7099 stays open for the database-span and metrics slices (3b and 3c), which are on hold under",
}

// claudeProseScreen is a completed turn: reply prose, an optional completion
// line, the box.
func claudeProseScreen(prose string, completion bool) []string {
	s := []string{"⏺ Reviewed the branch.", prose, "  - Nothing else is pending."}
	if completion {
		s = append(s, "✻ Worked for 25s · done")
	}
	return append(s, rule, "❯ ", rule, claudeHint)
}

func TestProseIsNotARunningSpinner(t *testing.T) {
	for name, prose := range proseRows {
		t.Run(name, func(t *testing.T) {
			if spinnerTimer(squash(prose)) {
				t.Errorf("spinnerTimer read prose as a timer: %q", prose)
			}
			// With its completion line the screen is idle, not unknown.
			if live, reason := IdleProof(claudeProseScreen(prose, true), "claude"); live != Idle {
				t.Errorf("idle screen with a completion line = %s %s, want idle", live, reason)
			}
			// Without one, the prose alone is not a running turn.
			if live, reason := IdleProof(claudeProseScreen(prose, false), "claude"); live == Busy {
				t.Errorf("prose alone read busy %s", reason)
			}
		})
	}
}

// Every timer shape a running spinner draws is a timer by itself: this pins
// spinnerTimer directly, so a regression in it cannot hide behind another cue.
func TestSpinnerTimerShapes(t *testing.T) {
	for _, row := range []string{
		"✽ Bunning… (5m 55s · ↓ 15.6k tokens)",
		"✻ Working… (12s · esc to interrupt)",
		"✢ Noodling… (0s · thinking)",
		"✶ Pondering… (1h 2m 3s · ↑ 4k tokens)",
		"✳ Churning (45s)",
		"✳ Churning (12.5s)",
		"  • Working (1s • esc to interrupt)",
		"（12s · thinking）", // full-width parentheses
		"✳ Churning (2 agents · 12s)",
		"✳ Churning (3 tasks · 1m 3s)",
		"(30s timeout)", // known limit: timer-shaped prose reads running, the safe side
	} {
		if !spinnerTimer(squash(row)) {
			t.Errorf("not read as a timer: %q", row)
		}
	}
}

// Words that begin like a unit are not a timer: the unit ends at a word edge.
func TestUnitMustEndAtAWordEdge(t *testing.T) {
	for _, row := range []string{"  - waited (10secs of output)", "  - (3 sessions, 2s3 left)", "  - (12 shards)"} {
		if spinnerTimer(squash(row)) {
			t.Errorf("read as a timer: %q", row)
		}
	}
}

// A token before the timer counts only when a spinner separator (· or •) sits
// between them: without one the parenthesis is prose. Longer timers and the
// bullet separator are timers too.
func TestTimerPrefixNeedsSeparator(t *testing.T) {
	for _, row := range []string{"  - (31 passed in 1.2s)", "  - (31 passed, 4s)", "  - (2 files changed in 3s)"} {
		if spinnerTimer(squash(row)) {
			t.Errorf("read as a timer without a separator: %q", row)
		}
	}
	for _, row := range []string{"✳ Churning (2 agents • 12s)", "✳ Churning (2 agents · 1m 3s)", "✳ Churning (3 tasks · 1h 2m 3s)"} {
		if !spinnerTimer(squash(row)) {
			t.Errorf("not read as a timer: %q", row)
		}
	}
}

// "done" ends a spinner only as a word (cli#4228): a running row that merely
// contains one is still running.
func TestDoneIsAWordNotASubstring(t *testing.T) {
	for _, row := range []string{
		"✻ Working… (12s · reading abandoned.go)",
		"✻ Working… (12s · esc to interrupt) abandoned",
		"✳ Churning (45s · undone)",
		"✳ Churning (45s · condoned)",
	} {
		if !spinnerTimer(squash(row)) {
			t.Errorf("running row with a word that contains done read as finished: %q", row)
		}
		if live, reason := IdleProof([]string{"  earlier output", row, rule, "❯ ", rule, claudeHint}, "claude"); live != Busy {
			t.Errorf("%q read %s %s, want busy", row, live, reason)
		}
	}
}

// A finished turn's row that still carries a timer is not a running spinner:
// the done and worked-for guards stay.
func TestFinishedTimerRowIsNotRunning(t *testing.T) {
	for _, row := range []string{"✻ Cooked (12s) · done", "Worked for (3s)", "✻ Cooked (2 agents · 12s) · done", "✻ Cooked (12s) · Done."} {
		if spinnerTimer(squash(row)) {
			t.Errorf("finished row read as a running timer: %q", row)
		}
	}
}

// Every running-turn row, Claude and Codex, still reads busy through IdleProof.
// The rows with no other busy cue ("Churning (45s)") carry the timer alone.
func TestRunningTurnRowsStayBusy(t *testing.T) {
	rows := []string{
		"✽ Bunning… (5m 55s · ↓ 15.6k tokens)",
		"✻ Working… (12s · esc to interrupt)",
		"✢ Noodling… (0s · thinking)",
		"✶ Pondering… (1h 2m 3s · ↑ 4k tokens)",
		"✳ Churning (45s)",
		"✳ Churning (2 agents · 12s)",
		"  • Working (1s • esc to interrupt)",
		"（12s · thinking）",
	}
	tails := map[string][]string{
		"claude": {rule, "❯ ", rule, claudeHint},
		"codex":  {"› Ask Codex to do anything", "  ? for shortcuts"},
	}
	// A row drawn into the other family's tail is a robustness check, not a shape
	// either client produces.
	for _, row := range rows {
		for family, tail := range tails {
			if live, reason := IdleProof(slices.Concat([]string{"  some earlier output", row}, tail), family); live != Busy {
				t.Errorf("%s: %q read %s %s, want busy", family, row, live, reason)
			}
		}
	}
	for _, c := range []struct {
		family string
		screen []string
	}{{"claude", claudeBusyEmpty}, {"codex", codexBusyEmpty}} {
		if live, reason := IdleProof(c.screen, c.family); live != Busy {
			t.Errorf("captured %s fixture read %s %s, want busy", c.family, live, reason)
		}
	}
}

// A running row that holds "done" as a whole word ("npm run done") is not read
// as a timer, and it is not idle proof either: IdleProof reads it unknown,
// never idle (cli#4274). The accepted failure is the unknown reading; the one
// that must never happen is typing into a working agent.
func TestRunningRowWithWholeWordDoneReadsUnknownNeverIdle(t *testing.T) {
	for _, row := range []string{
		"✻ Working… (12s · Bash(npm run done))",
		"✳ Churning (2 agents · 45s) done compiling",
	} {
		if spinnerTimer(squash(row)) {
			t.Errorf("row with a whole-word done read as a running timer: %q", row)
		}
		live, reason := IdleProof([]string{"  earlier output", row, rule, "❯ ", rule, claudeHint}, "claude")
		if live == Idle {
			t.Errorf("%q read idle (%s): a running row must never be idle proof", row, reason)
		}
		if live != Unknown {
			t.Errorf("%q read %s %s, want unknown", row, live, reason)
		}
	}
}
