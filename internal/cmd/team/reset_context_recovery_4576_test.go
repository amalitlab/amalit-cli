package team

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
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

// ---- the terminal check retries, then says so once ----

type precheckRun4576 struct {
	handle, reason string
	alerts         []string
	slept          time.Duration
	checks         int
}

func runPrecheck4576(t *testing.T, budget time.Duration, results ...string) precheckRun4576 {
	t.Helper()
	var r precheckRun4576
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	restore := SetPrecheckForTest(budget, nil, func(reason string) { r.alerts = append(r.alerts, reason) })
	defer restore()
	precheck.now = func() time.Time { return now }
	precheck.sleep = func(_ context.Context, d time.Duration) error { now = now.Add(d); r.slept += d; return nil }
	r.handle, r.reason = retryClearTerminal(context.Background(), nil, func() (string, string) {
		i := min(r.checks, len(results)-1)
		r.checks++
		if results[i] == "" {
			return "term_c", ""
		}
		return "", results[i]
	})
	return r
}

// A draft that goes away inside the budget lets the reset through, and nobody is told anything.
func TestARefusalThatPassesInsideTheBudgetPostsNothing4576(t *testing.T) {
	r := runPrecheck4576(t, 15*time.Minute, refusalDraft, refusalMenu, "")
	if r.handle != "term_c" || r.reason != "" || len(r.alerts) != 0 || r.checks != 3 {
		t.Fatalf("%+v", r)
	}
}

// A refusal that never passes: retried with backoff for the 15 minutes, then exactly one post and the refusal.
func TestAStagedPermanentRefusalPostsOnceAfterFifteenMinutesAndDoesNotLoop4576(t *testing.T) {
	r := runPrecheck4576(t, 15*time.Minute, refusalDraft)
	if r.reason != refusalDraft || r.handle != "" {
		t.Fatalf("still refused: %+v", r)
	}
	if len(r.alerts) != 1 || r.alerts[0] != refusalDraft {
		t.Fatalf("exactly one post, with the reason code: %v", r.alerts)
	}
	if r.slept < 14*time.Minute || r.slept > 15*time.Minute {
		t.Errorf("retried for the budget and not past it: %v", r.slept)
	}
	if r.checks < 10 || r.checks > 40 {
		t.Errorf("with backoff, not a tight loop: %d checks", r.checks)
	}
}

// What waiting cannot change is refused at once, with its one post.
func TestAnUnfixableRefusalPostsAtOnceWithoutWaiting4576(t *testing.T) {
	for _, reason := range []string{refusalNoTerminal, refusalNoBinding, refusalUnsupported} {
		r := runPrecheck4576(t, 15*time.Minute, reason)
		if r.slept != 0 || r.checks != 1 || len(r.alerts) != 1 || r.alerts[0] != reason {
			t.Errorf("%s: %+v", reason, r)
		}
	}
}

// ---- the post ----

func TestTheAlertIsPostedAsTheBoundWorkerWithNoScreenText4576(t *testing.T) {
	var gotApp, gotSession, gotText string
	oldPost, oldRoster := postResetAlert, rosterHostManager
	postResetAlert = func(_ context.Context, _ *cmdutil.Factory, app, session, text string) error {
		gotApp, gotSession, gotText = app, session, text
		return nil
	}
	rosterHostManager = func(context.Context, *cmdutil.Factory, string) string { return "hugo" }
	t.Cleanup(func() { postResetAlert, rosterHostManager = oldPost, oldRoster })
	t.Setenv(GitDirEnv, t.TempDir())
	if _, err := writeBinding(context.Background(), &binding{SessionID: "sess-9", WorkerID: "w-1", WorkerName: "Bo", AppID: "app-1"}); err != nil {
		t.Fatal(err)
	}
	alertHostManager(context.Background(), &cmdutil.Factory{ServerFlag: "http://example.invalid"}, resetTimeout)
	if gotApp != "app-1" || gotSession != "sess-9" {
		t.Fatalf("posted as the bound session in its app: %q %q", gotApp, gotSession)
	}
	if gotText != resetAlertBody("Bo", "hugo", resetTimeout) || !strings.HasPrefix(gotText, "@hugo") {
		t.Errorf("the text: %q", gotText)
	}
}

// No binding, no post: nothing is posted as anybody else.
func TestNoBindingNoAlert4576(t *testing.T) {
	posted := false
	old := postResetAlert
	postResetAlert = func(context.Context, *cmdutil.Factory, string, string, string) error { posted = true; return nil }
	t.Cleanup(func() { postResetAlert = old })
	t.Setenv(GitDirEnv, t.TempDir())
	alertHostManager(context.Background(), &cmdutil.Factory{ServerFlag: "http://example.invalid"}, resetTimeout)
	if posted {
		t.Fatal("posted with no binding")
	}
}
