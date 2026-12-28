package orcaterm

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// cli#4566: the update banner is not a turn's completion. The fixture is a REAL Claude Code 2.1.358 screen
// (testdata/update-installed-4566/README.md): a background subagent still runs and the row above the box is
// "Waiting for 1 background agent to finish". The banner rows the issue is about are put on it by these tests.

const (
	waitingRow4566 = 6  // "✻ Waiting for 1 background agent to finish"
	bannerRow4566  = 10 // a blank row of the capture: one blank row (11) is left between it and the box's top rule (12)
	ruleRow4566    = 12 // the box's top rule
	banner4566     = "✔ Update installed · /restart to apply"
)

func waitingCapture4566(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("testdata/update-installed-4566/waiting-for-agent.json")
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct{ Terminal struct{ Tail []string } }
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	tail := r.Result.Terminal.Tail
	if len(tail) <= ruleRow4566 {
		t.Fatalf("the capture has %d rows, want more than %d", len(tail), ruleRow4566)
	}
	if !strings.HasPrefix(tail[waitingRow4566], "✻ Waiting for 1 background agent") || !strings.HasPrefix(tail[ruleRow4566], "─") || tail[bannerRow4566] != "" || tail[11] != "" {
		t.Fatalf("the capture's layout moved: %q %q %q", tail[waitingRow4566], tail[bannerRow4566], tail[ruleRow4566])
	}
	return append([]string{}, tail...)
}

func with4566(t *testing.T, edit func(tail []string)) *Screen {
	t.Helper()
	tail := waitingCapture4566(t)
	edit(tail)
	return &Screen{Source: SourceScreen, Tail: tail}
}

func readsIdle4566(sc *Screen) (bool, string) {
	live, reason := IdleProof(sc.Tail, "claude")
	return live == Idle, reason
}

// The captured screen as drawn: nothing proves a turn ended.
func TestTheCapturedWaitingScreenIsNotIdle4566(t *testing.T) {
	sc := with4566(t, func([]string) {})
	if idle, reason := readsIdle4566(sc); idle {
		t.Fatalf("IdleProof = idle/%s on a screen that waits for a running agent", reason)
	}
	if got := Classify(agent("claude"), sc, now); got.Status == ts.Idle {
		t.Fatalf("Classify = %v, want a hold", got.Status)
	}
}

// The issue: the banner with a blank row under it (so it is not in the unbroken run of chrome above the box) used to
// be the row judged, and its text was an idle marker.
func TestABannerBehindABlankRowDoesNotMakeTheWaitingScreenIdle4566(t *testing.T) {
	sc := with4566(t, func(tail []string) { tail[bannerRow4566] = pad3947 + banner4566 })
	// cli#4572 turned the waiting row's reading from unknown/unrecognized-chrome into a hold: still not idle, now busy.
	if live, reason := IdleProof(sc.Tail, "claude"); live != Busy || reason != "waiting-for-agent" {
		t.Fatalf("IdleProof = %v/%s: the banner is skipped and the waiting row is judged, which holds the screen busy (busy/waiting-for-agent)", live, reason)
	}
	if got := Classify(agent("claude"), sc, now); got.Status == ts.Idle {
		t.Fatalf("Classify = %v, want a hold", got.Status)
	}
}

// Dropping the marker must not cost a finished worker its idle reading: over a real completion line the banner, blank
// row or not, is skipped and the completion line is the proof.
func TestABannerBehindABlankRowStillSkipsToARealCompletionLine4566(t *testing.T) {
	for name, edit := range map[string]func([]string){
		"banner, blank row, box": func(tail []string) {
			tail[waitingRow4566] = done3947
			tail[bannerRow4566] = pad3947 + banner4566
		},
		"banner, blank rows, box": func(tail []string) {
			tail[waitingRow4566] = done3947
			tail[bannerRow4566-2] = pad3947 + banner4566
		},
		"the other wording": func(tail []string) {
			tail[waitingRow4566] = done3947
			tail[bannerRow4566] = pad3947 + "✔ Update installed · Restart to update"
		},
	} {
		t.Run(name, func(t *testing.T) {
			sc := with4566(t, edit)
			if idle, reason := readsIdle4566(sc); !idle {
				t.Fatalf("IdleProof = %s: a completion line above the banner proves the turn ended", reason)
			}
		})
	}
}

// What the removed marker used to decide, and what the banner pattern does and does not skip (BLIND F1, F5; QA F1;
// LOCAL F1). Each reads unknown over the real waiting screen, or idle over a completion line, as stated.
func TestTheBannerPatternIsAnchoredAndKeepsTheTickVariant4566(t *testing.T) {
	over := func(row string, completion bool) (Liveness, string) {
		sc := with4566(t, func(tail []string) {
			if completion {
				tail[waitingRow4566] = done3947
			}
			tail[bannerRow4566] = row
		})
		return IdleProof(sc.Tail, "claude")
	}
	// The check-mark variant is skipped like the heavy one, so the completion line above it is the proof.
	if live, reason := over(pad3947+"✓ Update installed · /restart to apply", true); live != Idle {
		t.Errorf("tick banner over a completion line: %v/%s, want idle", live, reason)
	}
	// Not a banner, so not skipped: a row that merely quotes the words, a banner with no glyph, or the words mid-row.
	for name, row := range map[string]string{
		"quoted in output":       "  the log says: Update installed 3 packages",
		"no glyph":               pad3947 + "Update installed · /restart to apply",
		"glyph not at the start": "  see ✔ Update installed · /restart to apply above",
	} {
		t.Run(name, func(t *testing.T) {
			if live, reason := over(row, true); live == Idle {
				t.Errorf("over a completion line: idle/%s, but the row is judged, not skipped", reason)
			}
			if live, reason := over(row, false); live == Idle {
				t.Errorf("over the waiting row: idle/%s", reason)
			}
		})
	}
}

// A banner alone above the box, nothing else to judge, used to read idle by its own marker; it now proves nothing.
func TestABannerAloneProvesNothing4566(t *testing.T) {
	sc := with4566(t, func(tail []string) {
		tail[waitingRow4566] = ""
		tail[bannerRow4566] = pad3947 + banner4566
	})
	if live, reason := IdleProof(sc.Tail, "claude"); live != Unknown {
		t.Fatalf("IdleProof = %v/%s, want unknown", live, reason)
	}
}
