package team

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/intake"
)

// A clock the test moves, so the elapsed times are exact.
type fakeClock4496 struct{ t time.Time }

func (c *fakeClock4496) now() time.Time          { return c.t }
func (c *fakeClock4496) advance(d time.Duration) { c.t = c.t.Add(d) }

func newLog4496() (*phaseLog, *strings.Builder, *fakeClock4496) {
	var sb strings.Builder
	clk := &fakeClock4496{t: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)}
	p := newPhaseLog(&sb)
	p.now, p.start = clk.now, clk.t
	return p, &sb, clk
}

func TestPhaseLogFinishSaysWhereTheTimeWent4496(t *testing.T) {
	p, sb, clk := newLog4496()
	p.enter(phaseLock, "waiting for the feed lock")
	clk.advance(2 * time.Second)
	p.enter(phaseReconcile, "reconciling")
	clk.advance(70 * time.Second)
	p.enter(phaseList, "listing from adapter x")
	clk.advance(1500 * time.Millisecond)
	p.switchTo(phaseHeld, "checking page 1")
	clk.advance(500 * time.Millisecond)
	p.switchTo(phaseList, "listing from adapter x")
	clk.advance(time.Second)
	p.finish(nil)
	want := "find-untracked: waiting for the feed lock\n" +
		"find-untracked: reconciling\n" +
		"find-untracked: listing from adapter x\n" +
		"find-untracked: done in 1m15s (lock 2s, reconcile 1m10s, list 2.5s, held 500ms)\n"
	if sb.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", sb.String(), want)
	}
}

// A run that fails or is interrupted says where it was, not "done".
func TestPhaseLogFinishOnErrorNamesThePhase4496(t *testing.T) {
	p, sb, clk := newLog4496()
	p.enter(phaseList, "listing from adapter x")
	clk.advance(164 * time.Second)
	at := p.where()
	p.finish(errors.New("boom"))
	if !strings.HasSuffix(sb.String(), "find-untracked: stopped after 2m44s while listing from adapter x (list 2m44s)\n") {
		t.Fatalf("got %q", sb.String())
	}
	if at != "listing from adapter x" {
		t.Fatalf("where() before finish is the phase the run was in: %q", at)
	}
}

// Every method is a no-op without a run around it (the reconcile pass has its own tests).
func TestPhaseLogNilReceiverDoesNothing4496(t *testing.T) {
	var p *phaseLog
	p.enter(phaseLock, "x")
	p.switchTo(phaseList, "y")
	p.progress("z %d", 1)
	p.finish(errors.New("e"))
	if p.where() != "" {
		t.Fatal("a nil log is in no phase")
	}
	if phaseLogOf(context.Background()) != nil {
		t.Fatal("a context with no log yields nil")
	}
}

func TestNameInterruptOnlyRewritesABareInterrupt4496(t *testing.T) {
	bare := exitcode.Newf(exitcode.Cancelled, "interrupted")
	got := nameInterrupt(bare, "listing from adapter x")
	var ee *exitcode.CodedError
	if !errors.As(got, &ee) || ee.Code != exitcode.Cancelled || ee.Error() != "interrupted while listing from adapter x" {
		t.Fatalf("got %v", got)
	}
	for name, e := range map[string]error{
		"another code":        exitcode.Newf(exitcode.Error, "interrupted"),
		"another message":     exitcode.Newf(exitcode.Cancelled, "timed out"),
		"a plain error":       errors.New("interrupted"),
		"conflict, lock busy": exitcode.Newf(exitcode.Conflict, "another run holds the feed lock"),
	} {
		if out := nameInterrupt(e, "listing"); out != e {
			t.Errorf("%s: the error must come back untouched, got %v", name, out)
		}
	}
	if out := nameInterrupt(bare, ""); out != bare {
		t.Errorf("with no phase known the error is untouched, got %v", out)
	}
	if nameInterrupt(nil, "x") != nil {
		t.Error("nil stays nil")
	}
}

// An interrupt while the run waits for the feed lock says so (blind review F3 of #4496): another run holds
// the lock, this one is cancelled while it waits, and the phase it was in is the lock wait.
func TestInterruptDuringTheFeedLockWaitNamesTheLock4496(t *testing.T) {
	store := &intake.CursorStore{Path: filepath.Join(t.TempDir(), "intake-cursors.json")}
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = store.Serialize(context.Background(), "feed", func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	defer func() { close(release); <-done }()

	var sb strings.Builder
	p := newPhaseLog(&sb)
	ctx, cancel := context.WithCancel(withPhaseLog(context.Background(), p))
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	_, _, err := reconcile(ctx, nil, store, "feed", "app", nil, intake.Describe{})
	if err == nil {
		t.Fatal("a cancelled wait ends the run with an error")
	}
	at := p.where()
	if !strings.Contains(at, "waiting for the feed lock") {
		t.Fatalf("the run was in the lock wait: %q", at)
	}
	if got := nameInterrupt(err, at); !strings.Contains(got.Error(), "interrupted while waiting for the feed lock") {
		t.Fatalf("the error names the lock wait: %v", got)
	}
}

// The wrapped cause stays reachable after the phase is named (blind review F6).
func TestNameInterruptKeepsTheCause4496(t *testing.T) {
	cause := exitcode.Newf(exitcode.Cancelled, "interrupted")
	got := nameInterrupt(cause, "listing")
	if !errors.Is(got, cause) {
		t.Fatalf("errors.Is must still reach the original error: %v", got)
	}
}

// A cursor file that cannot be read is a failure of the reconcile pass, not of the lock wait it came after
// (blind review F5 of #4496).
func TestCursorReadFailureIsNotBlamedOnTheLockWait4496(t *testing.T) {
	path := filepath.Join(t.TempDir(), "intake-cursors.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	p := newPhaseLog(&sb)
	p.enter(phaseLock, "waiting for the feed lock")
	_, _, fatal := reconcileLocked(withPhaseLog(context.Background(), p), nil, &intake.CursorStore{Path: path}, "k", "app", nil, intake.Describe{})
	if fatal == nil {
		t.Fatal("an unreadable cursor file ends the run")
	}
	if got := p.where(); !strings.Contains(got, "reconciling") || strings.Contains(got, "lock") {
		t.Fatalf("the failure is the reconcile pass's: %q", got)
	}
}

// After idle() no phase is current, so a failure reported later (a result that cannot be written) is not
// blamed on the list the run had finished (local review F1 of #4500).
func TestIdleLeavesNoPhaseToBlame4496(t *testing.T) {
	var sb strings.Builder
	p := newPhaseLog(&sb)
	p.enter(phaseList, "listing from adapter x")
	p.idle()
	if got := p.where(); got != "" {
		t.Fatalf("an idle run is in no phase, got %q", got)
	}
}

// The first failure recorded is the one reported (local review F2 of #4500).
func TestFailedInKeepsTheFirstFailure4496(t *testing.T) {
	var sb strings.Builder
	p := newPhaseLog(&sb)
	p.enter(phaseList, "listing from adapter x")
	p.failedIn("first")
	p.failedIn("second")
	if got := p.where(); got != "first" {
		t.Fatalf("the first failure wins, got %q", got)
	}
}
