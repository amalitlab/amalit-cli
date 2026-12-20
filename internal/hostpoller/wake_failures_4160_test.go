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
