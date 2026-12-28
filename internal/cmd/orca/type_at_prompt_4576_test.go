package orca

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// hadron-cli#4576: the recovery line after the helper's own /clear.

func clearedScreen4576(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile("../../orcaterm/testdata/clear-notices-4576/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct{ Terminal struct{ Tail []string } }
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r.Result.Terminal.Tail
}

func recoveryStep(opts func(*TypeStep)) TypeStep {
	s := TypeStep{Handle: "term_c", Worktree: "/w/claude", Incarnation: "inc-term_c", NeedTurn: true,
		Text: func(string) (string, bool) { return "RECOVER", true }}
	opts(&s)
	return s
}

// Typed straight after the clear: one look, no wait, and the line goes to the cleared screen with its startup notices.
func TestImmediateTypesOnTheClearedScreenWithItsNotices4576(t *testing.T) {
	for _, name := range []string{"mail-notice.json", "model-notice.json"} {
		t.Run(name, func(t *testing.T) {
			s := &scriptOrca{screens: [][]string{clearedScreen4576(t, name)}, listFn: oneTerm("/w/claude"), stages: []string{"submitted", "turn_started"}}
			c, _ := stepClock(time.Minute)
			got := TypeAtEmptyPrompt(context.Background(), s.client(), recoveryStep(func(st *TypeStep) { st.Immediate, st.Family, st.AfterClear = true, "claude", true }), c)
			if got.Outcome != TypeSent {
				t.Fatalf("want sent, got %+v", got)
			}
			if sends := s.sends(); len(sends) != 1 || !strings.Contains(sends[0], "--text RECOVER --enter") {
				t.Fatalf("one send, got %q", sends)
			}
			if s.reads != 1 {
				t.Errorf("one look, got %d reads", s.reads)
			}
		})
	}
}

// Never while a turn runs, never over a draft, never into a dialog; nothing is typed and the caller's guarded step decides.
func TestImmediateTypesNothingOverARunningTurnADraftOrADialog4576(t *testing.T) {
	for name, screen := range map[string][]string{"running turn": busyScreen, "draft": draftScreen, "dialog": menuScreen} {
		t.Run(name, func(t *testing.T) {
			s := &scriptOrca{screens: [][]string{screen}, listFn: oneTerm("/w/claude")}
			c, _ := stepClock(time.Minute)
			got := TypeAtEmptyPrompt(context.Background(), s.client(), recoveryStep(func(st *TypeStep) { st.Immediate, st.Family, st.AfterClear = true, "claude", true }), c)
			if got.Outcome != TypeNotStarted && got.Outcome != TypeMismatch {
				t.Fatalf("want not_started, got %+v", got)
			}
			if n := len(s.sends()); n != 0 {
				t.Fatalf("%d sends", n)
			}
		})
	}
}

func TestImmediateStopsOnAChangedProcessAndOnAnotherChat4576(t *testing.T) {
	s := &scriptOrca{screens: [][]string{clearedScreen4576(t, "mail-notice.json")}, listFn: oneTerm("/w/claude")}
	c, _ := stepClock(time.Minute)
	st := recoveryStep(func(st *TypeStep) { st.Immediate, st.Family, st.Incarnation = true, "claude", "inc-other" })
	if got := TypeAtEmptyPrompt(context.Background(), s.client(), st, c); got.Outcome != TypeMismatch || len(s.sends()) != 0 {
		t.Fatalf("a different process: %+v, sends %q", got, s.sends())
	}
	two := &scriptOrca{screens: [][]string{clearedScreen4576(t, "mail-notice.json")}, listFn: func(int) []map[string]any {
		return []map[string]any{term("term_c", "/w/claude", "claude"), term("term_x", "/w/claude", "codex")}
	}}
	if got := TypeAtEmptyPrompt(context.Background(), two.client(), recoveryStep(func(st *TypeStep) { st.Immediate, st.Family = true, "claude" }), c); got.Outcome != TypeMismatch || len(two.sends()) != 0 {
		t.Fatalf("another chat in the worktree: %+v, sends %q", got, two.sends())
	}
}

// The guarded step reads the cleared screen as idle (the ordinary reading would wait forever) and types once.
func TestGuardedStepAfterClearTypesOnTheNoticeScreen4576(t *testing.T) {
	screen := clearedScreen4576(t, "mail-notice.json")
	s := &scriptOrca{screens: [][]string{busyScreen, screen, screen, screen}, listFn: oneTerm("/w/claude"), stages: []string{"submitted", "turn_started"}}
	c, _ := stepClock(time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), recoveryStep(func(st *TypeStep) { st.AfterClear = true }), c)
	if got.Outcome != TypeSent || len(s.sends()) != 1 {
		t.Fatalf("want one send, got %+v %q", got, s.sends())
	}
	// Without AfterClear the same screen is never ready: the step waits until its deadline and types nothing.
	plain := &scriptOrca{screens: [][]string{screen}, listFn: oneTerm("/w/claude")}
	c2, _ := stepClock(time.Minute)
	if got := TypeAtEmptyPrompt(context.Background(), plain.client(), recoveryStep(func(st *TypeStep) {}), c2); got.Outcome != TypeTimeout || len(plain.sends()) != 0 {
		t.Fatalf("the ordinary reading must stay unproven: %+v %q", got, plain.sends())
	}
}

func TestGuardedStepEndsWhenTheLineIsAlreadyOnTheScreen4576(t *testing.T) {
	screen := slices.Concat([]string{" ▐▛███▛█   Claude Code v2.1.358", "❯ RECOVER", "✽ Bunning… (3s)"}, []string{rule, "❯ ", rule, claudeHint})
	s := &scriptOrca{screens: [][]string{screen}, listFn: oneTerm("/w/claude")}
	c, _ := stepClock(time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), recoveryStep(func(st *TypeStep) {
		st.AfterClear = true
		st.AlreadyShows = func(tail []string) bool {
			return slices.ContainsFunc(tail, func(l string) bool { return strings.Contains(l, "RECOVER") })
		}
	}), c)
	if got.Outcome != TypeAlreadyThere || len(s.sends()) != 0 {
		t.Fatalf("already there, nothing typed: %+v %q", got, s.sends())
	}
}

// A dialog is waited out when asked (never typed into), and the deadline ends it as blocked_dialog.
func TestWaitOutDialogWaitsThenReportsTheDialog4576(t *testing.T) {
	s := &scriptOrca{screens: [][]string{menuScreen, menuScreen, idleScreen, idleScreen}, listFn: oneTerm("/w/claude")}
	c, _ := stepClock(time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), recoveryStep(func(st *TypeStep) { st.WaitOutDialog, st.NeedTurn = true, false }), c)
	if got.Outcome != TypeSent || len(s.sends()) != 1 {
		t.Fatalf("the dialog closed, then one send: %+v %q", got, s.sends())
	}
	stuck := &scriptOrca{screens: [][]string{menuScreen}, listFn: oneTerm("/w/claude")}
	c2, _ := stepClock(time.Minute)
	got = TypeAtEmptyPrompt(context.Background(), stuck.client(), recoveryStep(func(st *TypeStep) { st.WaitOutDialog = true }), c2)
	if got.Outcome != TypeBlockedDialog || len(stuck.sends()) != 0 {
		t.Fatalf("an open dialog ends as blocked_dialog, nothing typed: %+v %q", got, stuck.sends())
	}
}

func TestThePollBacksOffToItsCeiling4576(t *testing.T) {
	s := &scriptOrca{screens: [][]string{busyScreen}, listFn: oneTerm("/w/claude")}
	c, now := stepClock(10 * time.Minute)
	start := *now
	var waits []time.Duration
	c.Poll, c.PollMax = time.Second, 8*time.Second
	inner := c.Sleep
	c.Sleep = func(ctx context.Context, d time.Duration) error { waits = append(waits, d); return inner(ctx, d) }
	TypeAtEmptyPrompt(context.Background(), s.client(), recoveryStep(func(st *TypeStep) {}), c)
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second}
	if len(waits) < len(want) || !slices.Equal(waits[:len(want)], want) {
		t.Fatalf("waits %v, want a start of %v", waits, want)
	}
	if got := now.Sub(start); got < 10*time.Minute {
		t.Errorf("it waited out the deadline: %v", got)
	}
}
