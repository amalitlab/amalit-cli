package team

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// cli#4576: a reset never leaves an agent cleared without its recovery line, and a reset that cannot finish is never silent.

type alertLog4576 struct{ reasons []string }

func (a *alertLog4576) alert(reason string) { a.reasons = append(a.reasons, reason) }

// helperRunWith runs the helper with an alert recorder and a manual two-minute timer.
func helperRunWith(t *testing.T, fire *func()) (resetStatus, *alertLog4576) {
	t.Helper()
	log := &alertLog4576{}
	now := time.Date(2026, 12, 28, 0, 30, 0, 0, time.UTC)
	d := clearHelperDeps{
		clock:  orca.TypeClock{Now: func() time.Time { return now }, Sleep: func(context.Context, time.Duration) error { return nil }, Poll: time.Second, Deadline: now.Add(time.Hour)},
		record: func(resetStatus) error { return nil },
		now:    func() time.Time { return now },
		alert:  log.alert,
		afterFunc: func(_ time.Duration, f func()) func() bool {
			if fire != nil {
				*fire = f
			}
			return func() bool { return true }
		},
	}
	req := clearRequest{Version: 1, SessionID: "sess-1", WorkerID: "wkr-1", Checkpoint: "hrn:node:x:y:checkpoints:c", Handle: "term_c", Worktree: "/w/claude", StartedAt: now}
	return runClearHelperWith(context.Background(), d, req), log
}

// The recovery line is typed right after the clear, with no idle reading in between (a line typed straight after /clear is the
// first prompt of the cleared context, measured on Claude Code 2.1.358), and only to the process the clear went to.
func TestTheRecoveryLineIsTypedWithTheClearNotAfterAnIdleReading4576(t *testing.T) {
	steps := fakeTyping(t, sent("inc-1"), sent("inc-1"))
	got, log := helperRunWith(t, nil)
	if got.Outcome != resetCleared || len(log.reasons) != 0 {
		t.Fatalf("both typed is cleared and silent: %+v alerts %v", got, log.reasons)
	}
	if len(*steps) != 2 {
		t.Fatalf("two typings, got %d", len(*steps))
	}
	first, second := (*steps)[0], (*steps)[1]
	if first.Immediate || first.AfterClear {
		t.Errorf("the clear itself waits for a proven idle empty prompt: %+v", first)
	}
	if !second.Immediate || second.Family != "claude" || second.Incarnation != "inc-1" || !second.NeedTurn {
		t.Errorf("the recovery line is typed at once, for the family and process the clear went to, and must start a turn: %+v", second)
	}
}

// If Orca did not confirm a turn (or refused the send), the guarded step reads the screen as a just-cleared one, and does not
// type a second time what is already on it.
func TestAnUnconfirmedRecoveryFallsBackToTheAfterClearReading4576(t *testing.T) {
	steps := fakeTyping(t, sent("inc-1"), orca.TypeResult{Outcome: orca.TypeNotStarted, OrcaCode: "x"}, sent("inc-1"))
	got, log := helperRunWith(t, nil)
	if got.Outcome != resetCleared || len(log.reasons) != 0 {
		t.Fatalf("the fallback sent it: %+v alerts %v", got, log.reasons)
	}
	if len(*steps) != 3 {
		t.Fatalf("three typings, got %d", len(*steps))
	}
	third := (*steps)[2]
	if third.Immediate || !third.AfterClear || !third.NeedTurn || third.AlreadyShows == nil || third.Incarnation != "inc-1" {
		t.Fatalf("the fallback is guarded, reads as a clear screen and checks what is already there: %+v", third)
	}
	if !third.AlreadyShows([]string{" ▐▛███▛█   Claude Code v2.1.358", "❯ " + clearTriggerText(), "● on it"}) {
		t.Error("a screen that shows the recovery line is done, not typed again")
	}
	if third.AlreadyShows([]string{" ▐▛███▛█   Claude Code v2.1.358", "  1 more notice hidden (ctrl+o to expand)"}) {
		t.Error("a bare cleared screen is not")
	}
	if text, ok := third.Text("claude"); !ok || text != clearTriggerText() {
		t.Errorf("the same line: %q", text)
	}
}

// A mismatch after the clear is not retried: the process is not the one that was cleared.
func TestAChangedTerminalAfterTheClearIsNotRetried4576(t *testing.T) {
	steps := fakeTyping(t, sent("inc-1"), orca.TypeResult{Outcome: orca.TypeMismatch})
	got, log := helperRunWith(t, nil)
	if got.Outcome != resetTerminalMismatch || len(*steps) != 2 || len(log.reasons) != 1 || log.reasons[0] != resetTerminalMismatch {
		t.Fatalf("%+v steps %d alerts %v", got, len(*steps), log.reasons)
	}
}

// Every outcome but cleared tells the host manager, once, with the outcome as the reason code; the timeout posts at once.
func TestEveryUnfinishedResetAlertsOnce4576(t *testing.T) {
	for name, c := range map[string]struct {
		results []orca.TypeResult
		reason  string
	}{
		"timeout":                   {[]orca.TypeResult{{Outcome: orca.TypeTimeout}}, resetTimeout},
		"draft until the deadline":  {[]orca.TypeResult{{Outcome: orca.TypeDraft}}, resetDraft},
		"dialog until the deadline": {[]orca.TypeResult{{Outcome: orca.TypeBlockedDialog}}, resetBlockedDialog},
		"clear refused":             {[]orca.TypeResult{{Outcome: orca.TypeNotStarted, OrcaCode: "terminal_busy"}}, resetClearNotStarted},
		"terminal changed":          {[]orca.TypeResult{{Outcome: orca.TypeMismatch}}, resetTerminalMismatch},
		"recovery never started":    {[]orca.TypeResult{sent("i"), {Outcome: orca.TypeNotStarted}, {Outcome: orca.TypeTimeout}}, resetTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			fakeTyping(t, c.results...)
			_, log := helperRunWith(t, nil)
			if len(log.reasons) != 1 || log.reasons[0] != c.reason {
				t.Fatalf("one alert with reason %q, got %v", c.reason, log.reasons)
			}
		})
	}
}

// The clear was typed and the recovery line is still not in two minutes: tell at once, and keep trying; the later outcome
// does not post a second time.
func TestARecoveryLineNotTypedInTwoMinutesAlertsAtOnce4576(t *testing.T) {
	var fire func()
	script := []orca.TypeResult{sent("inc-1"), {Outcome: orca.TypeNotStarted}}
	n := 0
	old := typeStep
	typeStep = func(_ context.Context, _ *orcaterm.Client, s orca.TypeStep, _ orca.TypeClock) orca.TypeResult {
		n++
		if n == 3 {
			if fire == nil {
				t.Error("a two-minute timer must be running while the guarded step waits")
			} else {
				fire()
			}
			return orca.TypeResult{Outcome: orca.TypeTimeout}
		}
		return script[n-1]
	}
	t.Cleanup(func() { typeStep = old })
	_, log := helperRunWith(t, &fire)
	if len(log.reasons) != 1 || log.reasons[0] != resetRecoveryNotTyped {
		t.Fatalf("one alert, for the recovery line, got %v", log.reasons)
	}
}

// The helper waits out a menu or dialog (never typing into it) instead of stopping at its first sight of one.
func TestTheClearWaitsOutADialogInsteadOfStopping4576(t *testing.T) {
	steps := fakeTyping(t, orca.TypeResult{Outcome: orca.TypeTimeout})
	helperRunWith(t, nil)
	if !(*steps)[0].WaitOutDialog {
		t.Error("the clear step waits a dialog out")
	}
}

// The post names the worker, the reason code and the host manager, and holds nothing from a screen.
func TestTheAlertNamesTheWorkerTheReasonAndTheHostManager4576(t *testing.T) {
	body := resetAlertBody("Bo", "hugo", resetTimeout)
	for _, want := range []string{"@hugo", "Bo", "timeout", "reset-context"} {
		if !strings.Contains(body, want) {
			t.Errorf("the alert lacks %q: %q", want, body)
		}
	}
	if strings.Contains(body, "\n") || len(body) > 400 {
		t.Errorf("one short line: %q", body)
	}
}
