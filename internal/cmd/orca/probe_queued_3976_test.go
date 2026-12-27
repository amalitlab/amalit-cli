package orca

import (
	"context"
	"testing"

	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

// cli#3976: Claude Code draws a message queued behind the turn as the hint "Press up to edit queued messages" in the
// prompt box. `orca terminal input` reports it as a draft, on purpose: the answer is the same terminal-input@1 a typed
// draft gets (input "draft"), so a worker's self-reset refuses over a queued message (cli#3974). The screen is built
// from the issue's description of Claude Code 2.1.348, not captured live.
var queuedScreen = []string{"⏺ Working on it.", "✽ Bunning… (5m 55s · ↓ 1.2k tokens)", rule, "❯ Press up to edit queued messages", rule, claudeHint}

func TestQueuedMessageHintReadsAsADraft3976(t *testing.T) {
	r := newRig(t)
	r.joshua(queuedScreen)
	res, err := readWorkerInput(context.Background(), r.f, r.env, "w_j", "")
	if err != nil || res.Input != tp.InputDraft {
		t.Fatalf("a queued message is a draft, got %+v, %v", res, err)
	}
	if res.Reason != nil {
		t.Errorf("a draft carries no reason: %v", *res.Reason)
	}
}

// The same screen with the box empty is empty: only the hint holds it.
func TestAnEmptyBoxBesideTheQueuedScreenReadsEmpty3976(t *testing.T) {
	empty := []string{"⏺ Working on it.", "✽ Bunning… (5m 55s · ↓ 1.2k tokens)", rule, "❯ ", rule, claudeHint}
	r := newRig(t)
	r.joshua(empty)
	if res, err := readWorkerInput(context.Background(), r.f, r.env, "w_j", ""); err != nil || res.Input != tp.InputEmpty {
		t.Fatalf("want empty, got %+v, %v", res, err)
	}
}
