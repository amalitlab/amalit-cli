package hostpoller

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
)

// cli#4160, the follow-ups of cli#4135 (the failed-wake-read report). All of it stays on the host: nothing here
// sends the report to the server or raises an event.

// cancelledWakes is a wake source whose read is cut off by the poller's context (a shutdown): it cancels the context
// it was given and fails with the cancellation, wrapped as a transport would.
type cancelledWakes struct{ cancel context.CancelFunc }

func (c *cancelledWakes) Wakes(ctx context.Context) (WakePage, error) {
	c.cancel()
	return WakePage{}, fmt.Errorf("reading wakes: %w", ctx.Err())
}

// stepCancelled runs one step whose wake read is cancelled by the poller's shutdown, then puts the plain source back.
func stepCancelled(t *testing.T, p *Poller, back WakeSource, wd WakeDeliverer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.EnableWakes(&cancelledWakes{cancel: cancel}, wd)
	_ = p.Step(ctx) // a cancelled step may return its context's error; what counts is what it left behind
	p.Wait()
	p.EnableWakes(back, wd)
}

// Kills: counting a wake read that failed only because the poller was shutting down. 9 real failures, a cancelled read,
// then a 10th real one: the line is said at the 10th REAL failure, not at the cancelled one, and the status count the
// cancelled read reports is the run it found (9), neither grown nor cleared.
func TestACancelledWakeReadIsNotCountedAndLeavesTheRun4160(t *testing.T) {
	p, _, ws, wd := wakePoller(t)
	events := recordEvents(p)
	var reads []delivery.WakeRead
	p.WakeStep = func(r delivery.WakeRead) { reads = append(reads, r) }
	ws.err = errors.New("unavailable")
	stepN(t, p, delivery.WakeFailureLimit-1)
	first := reads[0].At

	stepCancelled(t, p, ws, wd)
	if n := failingLines(events()); n != 0 {
		t.Fatalf("a read cut off by shutdown was counted as the %dth failure: %d lines", delivery.WakeFailureLimit, n)
	}
	last := reads[len(reads)-1]
	if last.Failures != delivery.WakeFailureLimit-1 || !last.FailingSince.Equal(first) {
		t.Fatalf("a cancelled read must report the run it found (%d since %v), got %+v", delivery.WakeFailureLimit-1, first, last)
	}

	step(t, p) // the 10th real failure
	if n := failingLines(events()); n != 1 {
		t.Fatalf("the 10th real failure must say it: %d lines", n)
	}
	last = reads[len(reads)-1]
	if last.Failures != delivery.WakeFailureLimit || !last.FailingSince.Equal(first) {
		t.Fatalf("after the 10th real failure: %+v", last)
	}
}

// A cancelled read neither grows the run nor ends it: it did not answer. 8 real failures, a cancelled read, then real
// ones: nothing at the 9th real failure (a counted cancel would say it there), the line at the 10th (an ended run would not).
func TestACancelledWakeReadNeitherGrowsNorEndsTheRun4160(t *testing.T) {
	p, _, ws, wd := wakePoller(t)
	events := recordEvents(p)
	ws.err = errors.New("unavailable")
	stepN(t, p, delivery.WakeFailureLimit-2)
	stepCancelled(t, p, ws, wd)
	step(t, p) // the 9th real failure
	if n := failingLines(events()); n != 0 {
		t.Fatalf("a cancelled read was counted: %d lines at the 9th real failure", n)
	}
	step(t, p) // the 10th
	if n := failingLines(events()); n != 1 {
		t.Fatalf("a cancelled read ended the run: %d lines at the 10th real failure", n)
	}
}

// Kills: a scope refusal in the middle of a run that resets it (endWakeFailures in the scope branch: the 10th failure
// would then be said 5 later) or that counts (noteWakeReadFailed there: it would be said 4 early). BLIND F5, LOCAL F1 of cli#4151.
func TestAScopeRefusalInTheMiddleOfARunNeitherCountsNorResetsIt4160(t *testing.T) {
	p, _, ws, _ := wakePoller(t)
	events := recordEvents(p)
	var reads []delivery.WakeRead
	p.WakeStep = func(r delivery.WakeRead) { reads = append(reads, r) }
	ws.err = errors.New("unavailable")
	stepN(t, p, 5)
	first := reads[0].At

	ws.err = ErrDeliveryScope
	step(t, p)
	if len(reads) != 5 {
		t.Fatalf("a scope refusal reports no wake read, but %d were reported", len(reads))
	}

	ws.err = errors.New("unavailable")
	stepN(t, p, 4) // 5 + 4 = 9 real failures
	if n := failingLines(events()); n != 0 {
		t.Fatalf("5 + refusal + 4 is 9 failures, not 10: %d lines (the refusal counted)", n)
	}
	if last := reads[len(reads)-1]; last.Failures != 9 || !last.FailingSince.Equal(first) {
		t.Fatalf("the run after a refusal must go on from 5: %+v", last)
	}
	step(t, p) // the 10th real failure
	if n := failingLines(events()); n != 1 {
		t.Fatalf("the 10th real failure says it exactly once: %d lines (the refusal reset the run)", n)
	}
}

// The poller's output and the status file agree, end to end: the poller is wired to a real StatusBook the way the host
// wires it (WakeStep and DeliveryStep), and what `team host status` reads back is what the poller counted: the run, the
// time it began, a count that a scope refusal leaves alone, and a read that answers clearing it.
func TestTheStatusFileSaysWhatThePollerCounted4160(t *testing.T) {
	p, _, ws, _ := wakePoller(t)
	dir := t.TempDir()
	book := delivery.NewStatusBook(dir)
	p.WakeStep = book.ObserveWakes
	p.DeliveryStep = func(at time.Time, read string) {
		if err := book.Step(at, read); err != nil {
			t.Fatal(err)
		}
	}
	status := func() delivery.Status {
		t.Helper()
		st, err := delivery.ReadStatus(dir)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}

	ws.err = errors.New("unavailable")
	stepN(t, p, delivery.WakeFailureLimit)
	st := status()
	if st.WakeFailures != delivery.WakeFailureLimit || st.WakeFailingSince == nil || st.WakeRead != delivery.StepReadFailed {
		t.Fatalf("after %d failures the file says %+v", delivery.WakeFailureLimit, st)
	}
	since := *st.WakeFailingSince

	stepN(t, p, 2)
	if st = status(); st.WakeFailures != delivery.WakeFailureLimit+2 || !st.WakeFailingSince.Equal(since) {
		t.Fatalf("the run goes on from the same start: %+v (started %v)", st, since)
	}

	ws.err = ErrDeliveryScope
	step(t, p)
	if st = status(); st.WakeFailures != delivery.WakeFailureLimit+2 || !st.WakeFailingSince.Equal(since) {
		t.Fatalf("a scope refusal leaves the status count alone: %+v", st)
	}
	// The step code is the batch read's verdict plus a wake-only refusal beside a good batch read (deliverStep): the
	// file carries the code the poller computed, not a constant.
	if st.LastRead != delivery.StepReadFailed {
		t.Fatalf("a wake-only scope refusal beside good batches is a failed step: %q", st.LastRead)
	}

	ws.err = nil
	step(t, p)
	if st = status(); st.WakeFailures != 0 || st.WakeFailingSince != nil || st.WakeRead != delivery.StepRead {
		t.Fatalf("a read that answered clears the file: %+v", st)
	}
	if st.LastRead != delivery.StepRead {
		t.Fatalf("a clean step is recorded as read: %q", st.LastRead)
	}
}

// What the how-to says about a restart, proved rather than reasoned: the run lives in the poller's memory, so a restarted
// poller starts from zero, and its first step writes the status file without the old run (NewStatusBook restores the
// workers, not the wake run). Until then, while no poller is running, the file keeps the last warning and its time.
func TestARestartedPollerStartsTheRunAgainAndItsFirstStepDropsTheOldWarning4160(t *testing.T) {
	dir := t.TempDir()
	p, _, ws, _ := wakePoller(t)
	book := delivery.NewStatusBook(dir)
	p.WakeStep = book.ObserveWakes
	p.DeliveryStep = func(at time.Time, read string) {
		if err := book.Step(at, read); err != nil {
			t.Fatal(err)
		}
	}
	ws.err = errors.New("unavailable")
	stepN(t, p, delivery.WakeFailureLimit+3)
	st, err := delivery.ReadStatus(dir)
	if err != nil || st.WakeFailures != delivery.WakeFailureLimit+3 || st.WakeFailingSince == nil {
		t.Fatalf("before the restart: %+v (%v)", st, err)
	}

	// The process is gone: the file keeps the last warning, with the time of the step that wrote it.
	if kept, err := delivery.ReadStatus(dir); err != nil || kept.WakeFailures != delivery.WakeFailureLimit+3 || kept.LastStepAt.IsZero() {
		t.Fatalf("while no poller runs the file keeps the warning and its step time: %+v (%v)", kept, err)
	}

	// A new process on the same state directory: its count starts at zero, and the first step it writes drops the old run.
	p2, _, ws2, _ := wakePoller(t)
	book2 := delivery.NewStatusBook(dir)
	p2.WakeStep = book2.ObserveWakes
	p2.DeliveryStep = func(at time.Time, read string) {
		if err := book2.Step(at, read); err != nil {
			t.Fatal(err)
		}
	}
	events := recordEvents(p2)
	ws2.err = errors.New("unavailable")
	step(t, p2)
	st, err = delivery.ReadStatus(dir)
	if err != nil || st.WakeFailures != 1 {
		t.Fatalf("the restarted poller starts the run again: %+v (%v)", st, err)
	}
	stepN(t, p2, delivery.WakeFailureLimit-1)
	if n := failingLines(events()); n != 1 {
		t.Fatalf("the same outage is said again after a restart, once the new run reaches %d: %d lines", delivery.WakeFailureLimit, n)
	}
}

// Kills: a status book that carries the old process's wake run over a restart. The first wake read overwrites it, so
// only a step that reads no wakes (delivery wired without wakes) shows the difference: the file it writes must not
// keep the old warning, which is what the how-to says.
func TestARestartedPollersStepWithoutAWakeReadDropsTheOldWarning4160(t *testing.T) {
	dir := t.TempDir()
	old := delivery.NewStatusBook(dir)
	old.ObserveWakes(delivery.WakeRead{At: time.Now().UTC(), Read: delivery.StepReadFailed, Failures: delivery.WakeFailureLimit + 1, FailingSince: time.Now().UTC().Add(-time.Hour)})
	if err := old.Step(time.Now().UTC(), delivery.StepRead); err != nil {
		t.Fatal(err)
	}
	if st, err := delivery.ReadStatus(dir); err != nil || st.WakeFailures == 0 {
		t.Fatalf("the old process left a warning: %+v (%v)", st, err)
	}

	p, _, _, _, _ := deliveryPoller(t) // delivery on, wakes not enabled: this step reads none
	book := delivery.NewStatusBook(dir)
	p.WakeStep = book.ObserveWakes
	p.DeliveryStep = func(at time.Time, read string) {
		if err := book.Step(at, read); err != nil {
			t.Fatal(err)
		}
	}
	step(t, p)
	st, err := delivery.ReadStatus(dir)
	if err != nil || st.WakeFailures != 0 || st.WakeFailingSince != nil {
		t.Fatalf("a restarted poller's first step must not keep the old run: %+v (%v)", st, err)
	}
}
