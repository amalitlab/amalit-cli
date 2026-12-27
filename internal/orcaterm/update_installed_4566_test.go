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
	if !strings.HasPrefix(tail[waitingRow4566], "✻ Waiting for 1 background agent") || !strings.HasPrefix(tail[12], "─") || tail[bannerRow4566] != "" || tail[11] != "" {
		t.Fatalf("the capture's layout moved: %q %q %q", tail[waitingRow4566], tail[bannerRow4566], tail[12])
	}
	return append([]string{}, tail...)
}

func with4566(t *testing.T, edit func(tail []string)) *Screen {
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
	if idle, reason := readsIdle4566(sc); idle {
		t.Fatalf("IdleProof = idle/%s: a subagent is still running", reason)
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
