package team

import (
	"context"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
)

// cli#4578 part 2: the recovery line waits for the hook's signal. Each case of the issue, with the typing engine
// replaced (the engine's own Narrow behaviour is pinned in internal/cmd/orca).

type hookWorld struct {
	now      time.Time
	fired    bool
	sig      resetSignal
	sigOK    bool
	arrives  time.Duration // the clear-finished stamp lands after this much waiting; 0 = never
	prompt   bool          // a prompt is submitted before the helper looks
	pointer  bool          // the hook printed the pointer line
	slept    time.Duration
	typedAt  *time.Time
	recorded resetStatus
	logged   []resetLogEntry
}

func (w *hookWorld) run(t *testing.T) resetStatus {
	t.Helper()
	d := clearHelperDeps{
		clock: orca.TypeClock{
			Now: func() time.Time { return w.now },
			Sleep: func(_ context.Context, dur time.Duration) error {
				w.now = w.now.Add(dur)
				w.slept += dur
				if w.arrives > 0 && w.slept >= w.arrives {
					fin := w.now
					w.sig.ResetID, w.sig.SessionID, w.sig.ClearFinishedAt, w.sigOK = "r1", "sess-1", &fin, true
					if w.prompt {
						p := w.now
						w.sig.PromptSubmittedAt = &p
					}
					if w.pointer {
						p := w.now
						w.sig.PointerPrintedAt = &p
					}
				}
				return nil
			},
			Poll: time.Second, Deadline: w.now.Add(time.Hour),
		},
		record:    func(s resetStatus) error { w.recorded = s; return nil },
		log:       func(e resetLogEntry, _ string) error { w.logged = append(w.logged, e); return nil },
		now:       func() time.Time { return w.now },
		hookFired: func() bool { return w.fired },
		markTyped: func(at time.Time) error { w.typedAt = &at; return nil },
		signal:    func() (resetSignal, bool) { return w.sig, w.sigOK },
	}
	req := clearRequest{Version: 1, SessionID: "sess-1", ResetID: "r1", Checkpoint: "hrn:node:x:y:checkpoints:c", Handle: "term_c", Worktree: "/w", StartedAt: w.now}
	return runClearHelperWith(context.Background(), d, req)
}

func newWorld() *hookWorld {
	return &hookWorld{now: time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC), fired: true, arrives: 3 * time.Second}
}

func TestSignalThenNarrowCheckThenTheRecoveryLine4578(t *testing.T) {
	steps := fakeTyping(t, sent("i"), sent("i"))
	w := newWorld()
	got := w.run(t)
	if got.Outcome != resetCleared || got.Signal != signalHook || got.RecoveryLine != recoveryTyped || got.SignalAt == nil || got.ResetID != "r1" {
		t.Fatalf("%+v", got)
	}
	first, second := (*steps)[0], (*steps)[1]
	first.Text("claude") // the engine asks for the text at the moment it types
	if w.typedAt == nil {
		t.Error("the request was never stamped with the moment /clear was typed")
	}
	if !first.Narrow || first.TurnEnded == nil {
		t.Error("the clear is judged by the narrow check with the hook's turn stamp")
	}
	if !second.Narrow || !second.SkipTurn || !second.NoWait || !second.NeedTurn {
		t.Errorf("the recovery line: narrow check, no idle proof, refuse instead of waiting, a started turn seen: %+v", second)
	}
}

func TestAPromptSubmittedFirstTypesNothing4578(t *testing.T) {
	steps := fakeTyping(t, sent("i"))
	w := newWorld()
	w.prompt, w.pointer = true, true
	got := w.run(t)
	if len(*steps) != 1 || got.Outcome != resetCleared || got.RecoveryLine != recoveryPrompt || got.Signal != signalHook {
		t.Fatalf("%d typings, %+v", len(*steps), got)
	}
}

func TestANarrowRefusalAfterTheClearTypesNothingAndSaysWhy4578(t *testing.T) {
	for reason, want := range map[string]string{"draft": resetDraft, "menu_or_question": resetBlockedDialog, "unrecognized": resetRefusedAfterClear, "plan_mode": resetRefusedAfterClear} {
		t.Run(reason, func(t *testing.T) {
			steps := fakeTyping(t, sent("i"), orca.TypeResult{Outcome: orca.TypeRefused, Reason: reason})
			got := newWorld().run(t)
			if got.Outcome != want || got.RecoveryLine != recoveryRefused || got.Reason != reason || len(*steps) != 2 {
				t.Fatalf("%+v, %d typings", got, len(*steps))
			}
		})
	}
}

func TestNoSignalInAMinuteFallsBackToTheFullCheckNeverATimer4578(t *testing.T) {
	steps := fakeTyping(t, sent("i"), sent("i"))
	w := newWorld()
	w.arrives = 0
	got := w.run(t)
	if got.Signal != signalUnconfirmed || got.Outcome != resetClearUnconfirmed || got.RecoveryLine != recoveryTyped {
		t.Fatalf("%+v", got)
	}
	if w.slept < clearSignalWait {
		t.Errorf("waited %v, want the full %v before giving up", w.slept, clearSignalWait)
	}
	second := (*steps)[1]
	if second.Narrow || second.SkipTurn || second.NoWait {
		t.Errorf("the fallback is today's full screen check: %+v", second)
	}
	// and a screen check that refuses still refuses: the timer alone never types
	fakeTyping(t, sent("i"), orca.TypeResult{Outcome: orca.TypeDraft})
	w2 := newWorld()
	w2.arrives = 0
	if g := w2.run(t); g.Outcome != resetDraft || g.Signal != signalUnconfirmed {
		t.Fatalf("%+v", g)
	}
}

func TestNoHookOrAHookThatNeverFiredIsTodaysFlow4578(t *testing.T) {
	{
		name := "hook not fired in this session"
		t.Run(name, func(t *testing.T) {
			steps := fakeTyping(t, sent("i"), sent("i"))
			w := newWorld()
			w.fired = false
			got := w.run(t)
			(*steps)[0].Text("claude")
			if got.Signal != signalNone || got.Outcome != resetCleared || w.typedAt != nil {
				t.Fatalf("%+v typedAt=%v", got, w.typedAt)
			}
			if _, known := (*steps)[0].TurnEnded(); known {
				t.Error("with no hook the turn question belongs to the screen")
			}
			if second := (*steps)[1]; second.Narrow || second.SkipTurn {
				t.Errorf("the recovery line gets the full check: %+v", second)
			}
		})
	}
}

func TestTheSignalOfAnotherResetIsNotThisOnes4578(t *testing.T) {
	fakeTyping(t, sent("i"), sent("i"))
	w := newWorld()
	w.fired = true
	w.arrives = 0
	w.sig, w.sigOK = resetSignal{ResetID: "r0", SessionID: "sess-1", ClearFinishedAt: clearStamp4578(w.now)}, false // the dep filters foreign ids
	if got := w.run(t); got.Signal != signalUnconfirmed {
		t.Fatalf("%+v", got)
	}
}

// The turn question before the clear: the newest stamp decides, and a stamp the hook cannot settle is the screen's.
func TestTurnEndedFromTheHooksStampsBeforeTheClear4578(t *testing.T) {
	cases := map[string]struct {
		sig         resetSignal
		ok          bool
		ended, know bool
	}{
		"no stop stamp yet":     {resetSignal{}, true, false, false},
		"stopped":               {resetSignal{TurnStoppedAt: clearStamp4578(time.Now())}, true, true, true},
		"no signal file at all": {resetSignal{}, false, false, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			steps := fakeTyping(t, orca.TypeResult{Outcome: orca.TypeBlockedDialog})
			w := newWorld()
			w.sig, w.sigOK = c.sig, c.ok
			w.run(t)
			ended, known := (*steps)[0].TurnEnded()
			if ended != c.ended || known != c.know {
				t.Fatalf("ended=%v known=%v", ended, known)
			}
		})
	}
}

func clearStamp4578(t time.Time) *time.Time { return &t }

func TestSignalIsForThisResetAndSessionOnly4578(t *testing.T) {
	req := clearRequest{SessionID: "s1", ResetID: "r1"}
	for name, c := range map[string]struct {
		sg   resetSignal
		want bool
	}{
		"this reset":      {resetSignal{ResetID: "r1", SessionID: "s1"}, true},
		"another reset":   {resetSignal{ResetID: "r0", SessionID: "s1"}, false},
		"another session": {resetSignal{ResetID: "r1", SessionID: "s2"}, false},
		"an empty stamp":  {resetSignal{}, false},
	} {
		if got := signalIsFor(c.sg, req); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if signalIsFor(resetSignal{}, clearRequest{}) {
		t.Error("two empty ids matched: a request with no reset id has no signal")
	}
}

// A hook that was seen once and then stopped (a stale path, a removed entry) must not hold the reset: with no Stop stamp
// the screen's own full idle proof judges the turn, as with no hook at all.
func TestAHookSeenOnceThenSilentDoesNotHoldTheTurnQuestion4578(t *testing.T) {
	steps := fakeTyping(t, orca.TypeResult{Outcome: orca.TypeBlockedDialog})
	w := newWorld()
	w.sig, w.sigOK = resetSignal{}, false // seen, but no stamp ever arrives
	w.run(t)
	if _, known := (*steps)[0].TurnEnded(); known {
		t.Fatal("no stamp: the hook must say unknown so the screen decides")
	}
	steps = fakeTyping(t, orca.TypeResult{Outcome: orca.TypeBlockedDialog})
	w = newWorld()
	w.sig, w.sigOK = resetSignal{TurnStoppedAt: clearStamp4578(w.now)}, true
	w.run(t)
	if ended, known := (*steps)[0].TurnEnded(); !ended || !known {
		t.Fatalf("a Stop stamp settles it: ended=%v known=%v", ended, known)
	}
}

// A prompt first with the pointer printed: the conversation holds the way back, so nothing is typed and it is cleared. With
// NO pointer printed (no recover file) nothing recovered it: nothing is typed, and the outcome is not cleared.
func TestPromptFirstIsClearedOnlyWhenThePointerWasPrinted4578(t *testing.T) {
	for name, c := range map[string]struct {
		pointer bool
		want    string
	}{"pointer printed": {true, resetCleared}, "no pointer": {false, resetTriggerNotStarted}} {
		t.Run(name, func(t *testing.T) {
			steps := fakeTyping(t, sent("i"))
			w := newWorld()
			w.prompt, w.pointer = true, c.pointer
			got := w.run(t)
			if len(*steps) != 1 || got.Outcome != c.want || got.RecoveryLine != recoveryPrompt {
				t.Fatalf("%d typings, %+v", len(*steps), got)
			}
		})
	}
}

// The joins of cli#4576 (a lost reply) and cli#4578 (the hook): each path's record, so neither design hides the other.
func TestLostReplyJoinedWithTheHookAndWithoutIt4578(t *testing.T) {
	lost := orca.TypeResult{Outcome: orca.TypeUnconfirmed, Family: "claude", Incarnation: "i", OrcaCode: "unparsable", Reply: "killed"}
	t.Run("lost clear reply, hook stamp arrives: the stamp proves it", func(t *testing.T) {
		fakeTyping(t, lost, sent("i"))
		got := newWorld().run(t)
		if got.Outcome != resetCleared || got.Signal != signalHook {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("lost clear reply, no hook: unconfirmed", func(t *testing.T) {
		fakeTyping(t, lost, sent("i"))
		w := newWorld()
		w.fired = false
		got := w.run(t)
		if got.Outcome != resetClearUnconfirmed || got.Signal != signalNone {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("lost reply to the recovery line in the hook path: trigger_unconfirmed, never retyped", func(t *testing.T) {
		steps := fakeTyping(t, sent("i"), orca.TypeResult{Outcome: orca.TypeUnconfirmed, Incarnation: "i", Reply: "killed"})
		got := newWorld().run(t)
		if got.Outcome != resetTriggerUnconfirmed || len(*steps) != 2 {
			t.Fatalf("%+v, %d typings", got, len(*steps))
		}
	})
}

// cli#4577 and cli#4578 joined: the reset log says what the recovery line waited on, and whether the hook was on.
func TestTheResetLogNamesTheHookWhenItJudgedTheClear4578(t *testing.T) {
	fakeTyping(t, sent("i"), sent("i"))
	w := newWorld()
	got := w.run(t)
	if got.Outcome != resetCleared || len(w.logged) != 1 {
		t.Fatalf("%+v, %d log entries", got, len(w.logged))
	}
	e := w.logged[0]
	if !e.SessionHook || e.Recovery == nil || e.Recovery.WaitedOn != recoveryWaitedOnHook || e.Step != stepRecovery || e.ResetID != "r1" {
		t.Fatalf("hook path log: %+v recovery=%+v", e, e.Recovery)
	}
	fakeTyping(t, sent("i"), sent("i"))
	w2 := newWorld()
	w2.fired = false
	w2.run(t)
	if e := w2.logged[0]; e.SessionHook || e.Recovery == nil || e.Recovery.WaitedOn != recoveryWaitedOnScreen {
		t.Fatalf("no-hook path log: %+v recovery=%+v", e, e.Recovery)
	}
}
