package orca

import (
	"context"
	"testing"
	"time"

	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

// cli#4578 part 3 at the step: a Narrow TypeStep reads the prompt box and the terminal, and a step that is not Narrow
// still reads what it read before. The screens are typed from real captures (testdata in orcaterm has the captured
// ones); the rows put above or below the box are the test's.

var (
	unknownAbove = []string{"§§ a row no rule has seen §§", "", "  ✉ You've got mail · a letter from the Claude Code team", rule, "❯ ", rule, claudeHint}
	unknownBelow = []string{"✻ Crunched for 2s · done 5:17 PM", rule, "❯ ", rule, claudeHint, "  ◯ some row no footer rule knows"}
	queuedAlone  = []string{"❯ after that, say done", "  ⎿  Queued · ctrl+enter to send now", rule, "❯", rule, claudeHint}
)

const queuedHintText = "Press up to edit queued messages"

func narrowStep(text string) TypeStep {
	s := clearStep()
	s.Narrow = true
	s.Text = func(string) (string, bool) { return text, true }
	return s
}

func typed(t *testing.T, s *scriptOrca, step TypeStep, limit time.Duration) TypeResult {
	t.Helper()
	clock, _ := stepClock(limit)
	return TypeAtEmptyPrompt(context.Background(), s.client(), step, clock)
}

// Rows above the box no longer hold a reset whose turn the hook says has ended.
func TestANarrowStepTypesBehindAnUnknownRowAboveTheBox4578(t *testing.T) {
	s := &scriptOrca{screens: [][]string{unknownAbove}, listFn: oneTerm("/w/claude")}
	step := narrowStep("/clear")
	step.TurnEnded = func() (bool, bool) { return true, true }
	if got := typed(t, s, step, time.Minute); got.Outcome != TypeSent {
		t.Fatalf("want sent, got %+v", got)
	}
	if n := len(s.sends()); n != 1 {
		t.Fatalf("one send, got %d", n)
	}
}

// The control, and the per-caller proof: the same screen through a step that is not Narrow never types.
func TestTheSameScreenThroughAFullCheckStepStillNeverTypes4578(t *testing.T) {
	s := &scriptOrca{screens: [][]string{unknownAbove}, listFn: oneTerm("/w/claude")}
	step := clearStep()
	step.TurnEnded = func() (bool, bool) { return true, true } // ignored unless Narrow
	if got := typed(t, s, step, 5*time.Minute); got.Outcome == TypeSent || len(s.sends()) != 0 {
		t.Fatalf("a full-check step typed behind an unknown row: %+v, %d sends", got, len(s.sends()))
	}
}

// The turn question: the hook's stamps when it has them, the screen's full proof when it has not.
func TestANarrowStepAsksTheHookWhenTheTurnEndedAndTheScreenOtherwise4578(t *testing.T) {
	t.Run("the hook says the turn is still running", func(t *testing.T) {
		s := &scriptOrca{screens: [][]string{idleScreen}, listFn: oneTerm("/w/claude")}
		step := narrowStep("/clear")
		step.TurnEnded = func() (bool, bool) { return false, true }
		if got := typed(t, s, step, 3*time.Minute); got.Outcome != TypeTimeout || len(s.sends()) != 0 {
			t.Fatalf("a turn the hook says runs is never cleared, even on an idle-looking screen: %+v", got)
		}
	})
	t.Run("no hook stamp: the screen's full proof judges, and an unknown row above holds", func(t *testing.T) {
		s := &scriptOrca{screens: [][]string{unknownAbove}, listFn: oneTerm("/w/claude")}
		step := narrowStep("/clear")
		step.TurnEnded = func() (bool, bool) { return false, false }
		if got := typed(t, s, step, 3*time.Minute); got.Outcome == TypeSent || len(s.sends()) != 0 {
			t.Fatalf("without a hook the full screen check stands: %+v", got)
		}
	})
	t.Run("no hook stamp, an idle screen: sent", func(t *testing.T) {
		s := &scriptOrca{screens: [][]string{idleScreen}, listFn: oneTerm("/w/claude")}
		step := narrowStep("/clear")
		step.TurnEnded = func() (bool, bool) { return false, false }
		if got := typed(t, s, step, 3*time.Minute); got.Outcome != TypeSent {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("no hook stamp, a busy screen: waits", func(t *testing.T) {
		s := &scriptOrca{screens: [][]string{busyScreen}, listFn: oneTerm("/w/claude")}
		step := narrowStep("/clear")
		if got := typed(t, s, step, 3*time.Minute); got.Outcome != TypeTimeout || len(s.sends()) != 0 {
			t.Fatalf("got %+v", got)
		}
	})
}

// The recovery line on the hook's signal: no turn question, the box is the whole answer, and a refusal is at once.
func TestTheRecoveryLineStepRefusesAtOnceOnWhatTheNarrowCheckRefuses4578(t *testing.T) {
	step := func() TypeStep {
		s := narrowStep("[amalit reset] recover")
		s.SkipTurn, s.NoWait, s.NeedTurn = true, true, true
		return s
	}
	for name, c := range map[string]struct {
		screens []string
		draft   string
		want    string
	}{
		"a draft":                         {draftScreen, "", "draft"},
		"the queued hint WITH typed text": {[]string{"❯ after that", rule, "❯ do this too", rule, claudeHint}, "", "draft"},
		"a dialog":                        {menuScreen, "", "menu_or_question"},
		"an unknown row below the box":    {unknownBelow, "", "unrecognized"},
		"plan mode":                       {[]string{rule, "❯ ", rule, "  ⏸ plan mode on (shift+tab to cycle)"}, "", "plan_mode"},
	} {
		t.Run(name, func(t *testing.T) {
			s := &scriptOrca{screens: [][]string{c.screens}, drafts: []string{c.draft}, listFn: oneTerm("/w/claude"), stages: []string{"submitted", "turn_started"}}
			got := typed(t, s, step(), time.Minute)
			if got.Outcome != TypeRefused || got.Reason != c.want || len(s.sends()) != 0 {
				t.Fatalf("want refused/%s with nothing typed, got %+v, %d sends", c.want, got, len(s.sends()))
			}
		})
	}
	// ready: a busy screen with an unknown row above and the queued hint ALONE in the box
	for name, scr := range map[string][]string{"fresh box, unknown rows above": unknownAbove, "busy screen": busyScreen, "queued hint alone": queuedAlone} {
		t.Run("types on "+name, func(t *testing.T) {
			dr := ""
			if name == "queued hint alone" {
				dr = queuedHintText
			}
			s := &scriptOrca{screens: [][]string{scr}, drafts: []string{dr}, listFn: oneTerm("/w/claude"), stages: []string{"submitted", "turn_started"}}
			if got := typed(t, s, step(), time.Minute); got.Outcome != TypeSent || len(s.sends()) != 1 {
				t.Fatalf("got %+v, %d sends", got, len(s.sends()))
			}
		})
	}
}

// Still stops: another agent terminal in the worktree (the helper's own rule, which a Narrow step keeps).
func TestANarrowStepStillStopsOnASecondAgentTerminal4578(t *testing.T) {
	s := &scriptOrca{screens: [][]string{idleScreen}, listFn: func(int) []map[string]any {
		return []map[string]any{term("term_c", "/w/claude", "claude"), term("term_d", "/w/claude", "claude")}
	}}
	step := narrowStep("/clear")
	step.TurnEnded = func() (bool, bool) { return true, true }
	if got := typed(t, s, step, time.Minute); got.Outcome != TypeMismatch || len(s.sends()) != 0 {
		t.Fatalf("got %+v", got)
	}
}

// Narrow without NoWait: a dialog is a stop, a draft waits for the deadline, as the full check does.
func TestANarrowStepWithoutNoWaitKeepsTheHelpersWaiting4578(t *testing.T) {
	s := &scriptOrca{screens: [][]string{menuScreen}, listFn: oneTerm("/w/claude")}
	step := narrowStep("/clear")
	step.TurnEnded = func() (bool, bool) { return true, true }
	if got := typed(t, s, step, time.Minute); got.Outcome != TypeBlockedDialog || len(s.sends()) != 0 {
		t.Fatalf("a dialog stops: %+v", got)
	}
	s = &scriptOrca{screens: [][]string{draftScreen}, listFn: oneTerm("/w/claude")}
	if got := typed(t, s, step, time.Minute); got.Outcome != TypeDraft || len(s.sends()) != 0 {
		t.Fatalf("a draft waits and is reported at the deadline: %+v", got)
	}
}

// The pre-check: the narrow input reader, through the same terminal lookup as `orca terminal input`.
func TestTheNarrowInputReaderAndTheOtherReadersOnTheSameScreens4578(t *testing.T) {
	type want struct{ narrow, input tp.Input }
	for name, c := range map[string]struct {
		screen []string
		draft  string
		w      want
		reason string
	}{
		"unknown row above the box": {unknownAbove, "", want{tp.InputEmpty, tp.InputEmpty}, ""},
		"queued hint alone":         {queuedAlone, queuedHintText, want{tp.InputEmpty, tp.InputDraft}, ""},
		"queued hint with text":     {[]string{"❯ x", rule, "❯ and also this", rule, claudeHint}, queuedHintText, want{tp.InputDraft, tp.InputDraft}, ""},
		"a real draft":              {draftScreen, "", want{tp.InputDraft, tp.InputDraft}, ""},
		"a dialog":                  {menuScreen, "", want{tp.InputMenu, tp.InputMenu}, ""},
		"unknown row below the box": {unknownBelow, "", want{tp.InputUnknown, tp.InputUnknown}, "unrecognized"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.joshua(c.screen)
			if c.draft != "" {
				r.orca.drafts = map[string]string{"term_j": c.draft}
			}
			res, err := readWorkerResetInput(context.Background(), r.f, r.env, "w_j", "")
			if err != nil || res.Input != c.w.narrow {
				t.Fatalf("narrow reader: got %+v, %v, want %s", res, err, c.w.narrow)
			}
			if c.reason != "" && (res.Reason == nil || string(*res.Reason) != c.reason) {
				t.Fatalf("narrow reader reason %v, want %s", res.Reason, c.reason)
			}
			if res.Text != nil {
				t.Fatalf("the narrow reader never carries the box's text")
			}
			other, err := readWorkerInput(context.Background(), r.f, r.env, "w_j", "")
			if err != nil || other.Input != c.w.input {
				t.Fatalf("`orca terminal input` must read as before: got %s, want %s (%v)", other.Input, c.w.input, err)
			}
		})
	}
}

// `amalit orca terminal context reset` (a host typing from outside) keeps its full check: the queued hint is a draft
// and an unknown row above the box holds it, as before cli#4578.
func TestOrcaTerminalContextResetKeepsItsFullCheck4578(t *testing.T) {
	for name, c := range map[string]struct {
		screen []string
		draft  string
		reason string
	}{
		"queued hint alone": {queuedAlone, queuedHintText, "draft"},
		"unknown row above": {unknownAbove, "", "unrecognized"},
		"unknown row below": {unknownBelow, "", "unrecognized"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.joshua(c.screen)
			if c.draft != "" {
				r.orca.drafts = map[string]string{"term_j": c.draft}
			}
			code, out := r.reset(t, true, "Joshua", "--yes")
			m := decode(t, out)
			if code != 5 || m["result"] != "refused" || m["reason"] != c.reason || len(r.sends()) != 0 {
				t.Fatalf("exit %d, %v, sends %q", code, m, r.sends())
			}
		})
	}
}

// Victor's read of cor:agt:050:27 (cli#4578): a "turn stopped" stamp does not say a background subagent is done. Before
// the clear the waiting-for-agent row holds the reset whatever the stamps say; a Stop can be stamped while one runs.
func TestAStopStampDoesNotReleaseAHoldForABackgroundAgent4578(t *testing.T) {
	waiting := []string{"✻ Waiting for 1 background agent to finish", rule, "❯ ", rule, claudeHint}
	s := &scriptOrca{screens: [][]string{waiting}, listFn: oneTerm("/w/claude")}
	step := narrowStep("/clear")
	step.TurnEnded = func() (bool, bool) { return true, true }
	if got := typed(t, s, step, 3*time.Minute); got.Outcome == TypeSent || len(s.sends()) != 0 {
		t.Fatalf("the clear went to an agent waiting on a background agent: %+v, %d sends", got, len(s.sends()))
	}
	// the same screen without the row: released, so the test cannot pass by the hold alone
	idle := []string{"✻ Crunched for 2s", rule, "❯ ", rule, claudeHint}
	s2 := &scriptOrca{screens: [][]string{idle}, listFn: oneTerm("/w/claude")}
	if got := typed(t, s2, step, time.Minute); got.Outcome != TypeSent {
		t.Fatalf("the control did not send: %+v", got)
	}
	// and after the clear (SkipTurn: the recovery line) the hold is not asked for
	s3 := &scriptOrca{screens: [][]string{waiting}, listFn: oneTerm("/w/claude")}
	rec := narrowStep("hello")
	rec.SkipTurn, rec.NoWait = true, true
	if got := typed(t, s3, rec, time.Minute); got.Outcome != TypeSent {
		t.Fatalf("after the clear the row is not a hold: %+v", got)
	}
}
