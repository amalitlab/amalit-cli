package orcaterm

import (
	"slices"
	"testing"
)

// cli#4196: spinnerTimer read ordinary reply prose as a running spinner when a
// row held "(" + digit and a digit + "s" anywhere, unrelated to each other.
// The other half of the pin, the one that matters most: every real running-turn
// row must still read busy, because a running turn read as idle lets delivery
// type into a working agent.

// proseRows4196 are the three rows Hugo found on orca1 (#4196). The first two
// are quoted from the issue. The text of the third was not available to the
// builder, only its shape ("(3b and 3c)" for the paren-digit half, a digit and
// an "s" elsewhere in the row), so that row is a reconstruction with that shape
// and is red on main; swap in the captured row when Hugo supplies it.
var proseRows4196 = map[string]string{
	"31 passed, 1 skipped": "  - Branch: CI is green (31 passed, 1 skipped). The branch is not behind main, and its head is the one reviewed.",
	"(1472 s) prose":       "  - The replay took (1472 s) end to end on the shared host.",
	"(3b and 3c)":          "  - Slices (3b and 3c) were merged as one change, 2 skipped by design.",
}

// claudeProseScreen4196 is a completed turn: reply prose, a completion line, the box.
func claudeProseScreen4196(prose string, completion bool) []string {
	s := []string{"⏺ Reviewed the branch.", prose, "  - Nothing else is pending."}
	if completion {
		s = append(s, "✻ Worked for 25s · done")
	}
	return append(s, rule, "❯ ", rule, claudeHint)
}

func TestProseIsNotARunningSpinner4196(t *testing.T) {
	for name, prose := range proseRows4196 {
		t.Run(name, func(t *testing.T) {
			if spinnerTimer(squash(prose)) {
				t.Errorf("spinnerTimer read prose as a timer: %q", prose)
			}
			live, reason := IdleProof(claudeProseScreen4196(prose, true), "claude")
			if live != Idle {
				t.Errorf("idle screen with a completion line = %s %s, want idle", live, reason)
			}
			// Acceptance 2: with the row no longer misread, a screen that has its
			// completion line must not fall to unknown/unrecognized-chrome.
			if live, reason := IdleProof(claudeProseScreen4196(prose, true), "claude"); live == Unknown {
				t.Errorf("fell to %s %s", live, reason)
			}
			// Without a completion line the prose alone is not a running turn.
			if live, reason := IdleProof(claudeProseScreen4196(prose, false), "claude"); live == Busy {
				t.Errorf("prose alone read busy %s", reason)
			}
		})
	}
}

// Every captured running-turn shape, Claude and Codex, still reads busy.
func TestRunningTurnRowsStayBusy4196(t *testing.T) {
	rows := []string{
		"✽ Bunning… (5m 55s · ↓ 15.6k tokens)",
		"✻ Working… (12s · esc to interrupt)",
		"✢ Noodling… (0s · thinking)",
		"✶ Pondering… (1h 2m 3s · ↑ 4k tokens)",
		"✳ Churning… (45s)",
		"  • Working (1s • esc to interrupt)",
		"  • Working (0s · thinking)",
		"（12s · thinking）", // full-width parentheses
	}
	for _, row := range rows {
		if !spinnerTimer(squash(row)) && !runningTurn(squash(row), "claude") && !runningTurn(squash(row), "codex") {
			t.Errorf("not a running turn: %q", row)
		}
		for _, fam := range []string{"claude", "codex"} {
			screen := slices.Concat([]string{"  some earlier output", row}, claudeBoxTail4196(fam))
			if live, reason := IdleProof(screen, fam); live != Busy {
				t.Errorf("%s: %q read %s %s, want busy", fam, row, live, reason)
			}
		}
	}
	for _, s := range [][]string{claudeBusyEmpty, codexBusyEmpty} {
		fam := "claude"
		if slices.Equal(s, codexBusyEmpty) {
			fam = "codex"
		}
		if live, reason := IdleProof(s, fam); live != Busy {
			t.Errorf("captured %s fixture read %s %s, want busy", fam, live, reason)
		}
	}
}

func claudeBoxTail4196(family string) []string {
	if family == "codex" {
		return []string{"› Ask Codex to do anything", "  ? for shortcuts"}
	}
	return []string{rule, "❯ ", rule, claudeHint}
}

// A finished turn's row that still carries a timer is not a running spinner:
// the done / worked-for guards stay.
func TestFinishedTimerRowIsNotRunning4196(t *testing.T) {
	for _, row := range []string{"✻ Cooked (12s) · done", "Worked for (3s)"} {
		if spinnerTimer(squash(row)) {
			t.Errorf("finished row read as a running timer: %q", row)
		}
	}
}
