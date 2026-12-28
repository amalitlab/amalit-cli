package orcaterm

import (
	"testing"

	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// cli#4572: a "Waiting for N background agent(s) to finish" row that is the newest evidence holds the terminal busy, however
// many notice rows and blank rows sit under it. The screen is the REAL Claude Code 2.1.358 capture of #4566
// (testdata/update-installed-4566/README.md); the rows put on it are the tests' edit, typed, not drawn (the issue: not yet
// seen drawn). Victor's four conditions: (1) a completion line that names a running agent never proves idle and never ends the
// hold; (2) the reading is busy, not locked; (3) the hold ends on a newer completion line that names no running agent;
// (4) subagents only.

const (
	cooked4572 = "✻ Cooked for 3m 2s · 1 background agent still running"
	worked4572 = "✻ Worked for 3m 2s"
	// the screen's blank rows 7..11 are above the box's rule (12): a row at 8 has blank rows 9-11 under it, one at 10 has one.
)

var notices4572 = map[string]string{
	"update available":                    pad3947 + "Update available! Run: claude update",
	"clear hint":                          pad3947 + "new task? /clear to save 128k tokens",
	"share":                               pad3947 + "Share Claude Code and earn extra usage · /passes",
	"update installed":                    pad3947 + banner4566,
	"a completion naming a running agent": "✻ Cooked for 3m 2s · 1 background agent still running",
}

func holdsBusy4572(t *testing.T, sc *Screen) {
	t.Helper()
	live, reason := IdleProof(sc.Tail, "claude")
	if live != Busy || reason != "waiting-for-agent" {
		t.Fatalf("IdleProof = %v/%s, want busy/waiting-for-agent", live, reason)
	}
	if got := Classify(agent("claude"), sc, now); got.Status != ts.Busy {
		t.Fatalf("Classify = %v/%v, want busy (not locked)", got.Status, got.Reason)
	}
}

// Condition 2 on the capture as drawn: the waiting row alone is busy, where it used to be locked/unrecognized.
func TestTheCapturedWaitingScreenIsBusyNotLocked4572(t *testing.T) {
	holdsBusy4572(t, with4566(t, func([]string) {}))
}

// The issue: each notice or completion-shaped row in a blank row above the box, one blank row under it, used to make the
// screen read idle. Now the waiting row above it is still the newest evidence.
func TestNoticeRowsUnderTheWaitingRowDoNotMakeItIdle4572(t *testing.T) {
	for name, row := range notices4572 {
		for at, label := range map[int]string{bannerRow4566: "one blank row under it", 8: "three blank rows under it"} {
			t.Run(name+", "+label, func(t *testing.T) {
				holdsBusy4572(t, with4566(t, func(tail []string) { tail[at] = row }))
			})
		}
	}
	t.Run("all of them at once", func(t *testing.T) {
		holdsBusy4572(t, with4566(t, func(tail []string) {
			tail[7], tail[8], tail[9], tail[10] = notices4572["update available"], notices4572["share"], notices4572["a completion naming a running agent"], notices4572["clear hint"]
		}))
	})
}

// Condition 1: a completion line that names a running agent is no proof of idle, alone or under a waiting row.
func TestACompletionNamingARunningAgentIsNeverIdleProof4572(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		holdsBusy4572(t, with4566(t, func(tail []string) { tail[waitingRow4566] = cooked4572 }))
	})
	t.Run("plural", func(t *testing.T) {
		holdsBusy4572(t, with4566(t, func(tail []string) {
			tail[waitingRow4566] = "✻ Cooked for 3m 2s · 3 background agents still running"
		}))
	})
	t.Run("it does not end a hold", func(t *testing.T) {
		holdsBusy4572(t, with4566(t, func(tail []string) { tail[waitingRow4566-1], tail[waitingRow4566] = tail[waitingRow4566], cooked4572 }))
	})
}

// Condition 3: a newer completion line that names no running agent ends the hold, and the screen reads as it does for that line.
func TestANewerCompletionThatNamesNoAgentEndsTheHold4572(t *testing.T) {
	for name, line := range map[string]string{"worked for": worked4572, "with a time of day": done3947} {
		t.Run(name, func(t *testing.T) {
			sc := with4566(t, func(tail []string) { tail[bannerRow4566] = line })
			if live, reason := IdleProof(sc.Tail, "claude"); live != Idle || reason != "completed-turn" {
				t.Fatalf("IdleProof = %v/%s, want idle/completed-turn", live, reason)
			}
			// The agent panel under the box (the capture's last rows) is gone once the agents are: Classify reads the composer
			// as it does on any idle screen.
			sc.Tail = sc.Tail[:17]
			if got := Classify(agent("claude"), sc, now); got.Status != ts.Idle {
				t.Fatalf("Classify = %v/%v, want idle", got.Status, got.Reason)
			}
		})
	}
	t.Run("notices under that completion line do not undo it", func(t *testing.T) {
		sc := with4566(t, func(tail []string) { tail[8], tail[bannerRow4566] = worked4572, notices4572["clear hint"] })
		if live, _ := IdleProof(sc.Tail, "claude"); live != Idle {
			t.Fatalf("IdleProof = %v, want idle", live)
		}
	})
	t.Run("a completion line ABOVE the waiting row does not end it", func(t *testing.T) {
		holdsBusy4572(t, with4566(t, func(tail []string) { tail[waitingRow4566-1] = worked4572 }))
	})
}

// Condition 4, and what the pattern is: subagents only, one closed shape, at the start of the row.
func TestOnlyAWaitingForAgentsRowHolds4572(t *testing.T) {
	for name, row := range map[string]string{
		"a background shell":    "✻ Waiting for 1 background shell to finish",
		"quoted in output":      "  the log says ✻ Waiting for 1 background agent to finish",
		"no count":              "✻ Waiting for background agents to finish",
		"another thing to wait": "✻ Waiting for the build to finish",
	} {
		t.Run(name, func(t *testing.T) {
			sc := with4566(t, func(tail []string) { tail[waitingRow4566] = row })
			if live, reason := IdleProof(sc.Tail, "claude"); live == Busy {
				t.Fatalf("IdleProof = busy/%s for %q", reason, row)
			}
		})
	}
	t.Run("plural", func(t *testing.T) {
		holdsBusy4572(t, with4566(t, func(tail []string) { tail[waitingRow4566] = "✻ Waiting for 3 background agents to finish" }))
	})
}

// The reading is for Claude only: the same row above a Codex prompt means nothing.
func TestTheWaitingHoldIsClaudeOnly4572(t *testing.T) {
	tail := []string{"• ok", "", "✻ Waiting for 1 background agent to finish", "", "› Ask Codex to do anything", "", "  ? for shortcuts"}
	if live, reason := IdleProof(tail, "codex"); live == Busy {
		t.Fatalf("codex IdleProof = busy/%s", reason)
	}
}

// BLIND F1, QA F1, LOCAL F1: the hold is the NEWEST evidence. Once the transcript draws anything but a notice under the waiting
// row (the agent's result, an answer, a tool row), the hold is over, completion line or not, and the screen is judged as it
// always was: a notice under such a row is no longer hidden behind the waiting row.
func TestAnythingButANoticeUnderTheWaitingRowEndsTheHold4572(t *testing.T) {
	for name, row := range map[string]string{
		"the agent's result":            "● Agent finished · 3m 34s",
		"an answer":                     "● The sleep is done, nothing else to do.",
		"a tool row":                    "  ⎿  Read 3 files",
		"a row that says it still runs": "● note: 1 background agent still running, per the log",
	} {
		t.Run(name, func(t *testing.T) {
			sc := with4566(t, func(tail []string) { tail[8] = row })
			if live, reason := IdleProof(sc.Tail, "claude"); live == Busy {
				t.Fatalf("IdleProof = busy/%s with %q under the waiting row", reason, row)
			}
			// the same row, then a /clear hint: it was idle on main and is idle here
			sc = with4566(t, func(tail []string) { tail[8], tail[bannerRow4566] = row, notices4572["clear hint"] })
			if live, reason := IdleProof(sc.Tail, "claude"); live == Busy {
				t.Fatalf("IdleProof = busy/%s with %q and a notice under the waiting row", reason, row)
			}
		})
	}
}

// BLIND F3: a completion naming a running agent, then a newer one naming none: the newer one ends the hold. And the reverse.
func TestTheNewestCompletionLineDecidesTheHold4572(t *testing.T) {
	sc := with4566(t, func(tail []string) { tail[waitingRow4566], tail[8] = cooked4572, worked4572 })
	if live, _ := IdleProof(sc.Tail, "claude"); live != Idle {
		t.Fatalf("a plain completion under one naming an agent: %v, want idle", live)
	}
	holdsBusy4572(t, with4566(t, func(tail []string) { tail[waitingRow4566], tail[8] = worked4572, cooked4572 }))
}

// BLIND F5: a count of zero names no running agent.
func TestZeroRunningAgentsIsNotAHold4572(t *testing.T) {
	sc := with4566(t, func(tail []string) {
		tail[waitingRow4566] = "✻ Cooked for 3m 2s · 0 background agents still running"
	})
	if live, _ := IdleProof(sc.Tail, "claude"); live == Busy {
		t.Fatalf("IdleProof = %v, want not busy", live)
	}
}

// LOCAL F3: the compaction completion line ends a hold like any completion line.
func TestACompactionLineEndsTheHold4572(t *testing.T) {
	sc := with4566(t, func(tail []string) { tail[8] = "✻ Compacted while idle" })
	if live, _ := IdleProof(sc.Tail, "claude"); live != Idle {
		t.Fatalf("IdleProof = %v, want idle", live)
	}
}

// LOCAL F2, QA F2: only a COMPLETION line that names a running agent speaks for one; an ordinary row that says so does not.
func TestAnOrdinaryRowNamingARunningAgentDoesNotHold4572(t *testing.T) {
	sc := with4566(t, func(tail []string) { tail[waitingRow4566] = "● note: 1 background agent still running, per the log" })
	if live, reason := IdleProof(sc.Tail, "claude"); live == Busy {
		t.Fatalf("IdleProof = busy/%s", reason)
	}
}
