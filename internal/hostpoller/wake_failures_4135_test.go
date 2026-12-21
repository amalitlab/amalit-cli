package hostpoller

import (
	"errors"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
)

// cli#4135: a run of failed wake reads is said once, on the WakeFailureLimit-th, and reported to
// `team host status` through the wake read. A read that answered ends the run.

func failingLines(events []Event) int {
	n := 0
	for _, e := range events {
		if e.Kind == "wake-read-failing" {
			n++
		}
	}
	return n
}

func stepN(t *testing.T, p *Poller, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		step(t, p)
	}
}

// Kills: a limit one too high or one too low (9 must say nothing, 10 must say it), and a line that repeats.
func TestTenFailedWakeReadsInARowAreSaidOnceAndNineAreNot4135(t *testing.T) {
	p, _, ws, _ := wakePoller(t)
	events := recordEvents(p)
	var reads []delivery.WakeRead
	p.WakeStep = func(r delivery.WakeRead) { reads = append(reads, r) }
	ws.err = errors.New("unavailable")
	stepN(t, p, delivery.WakeFailureLimit-1)
	if n := failingLines(events()); n != 0 {
		t.Fatalf("%d lines after %d failures", n, delivery.WakeFailureLimit-1)
	}
	if last := reads[len(reads)-1]; last.Failures != delivery.WakeFailureLimit-1 {
		t.Fatalf("the status count after 9 is %d", last.Failures)
	}
	step(t, p)
	if n := failingLines(events()); n != 1 {
		t.Fatalf("%d lines after 10 failures", n)
	}
	var line Event
	for _, e := range events() {
		if e.Kind == "wake-read-failing" {
			line = e
		}
	}
	if !strings.Contains(line.Detail, "10 wake reads in a row") || !strings.Contains(line.Detail, "since "+reads[0].At.UTC().Format("2006-01-02T15:04:05Z")) {
		t.Fatalf("the line carries the count and the first failure: %q", line.Detail)
	}
	stepN(t, p, 5)
	if n := failingLines(events()); n != 1 {
		t.Fatalf("a second line in the same episode: %d", n)
	}
	last := reads[len(reads)-1]
	if last.Failures != delivery.WakeFailureLimit+5 || !last.FailingSince.Equal(reads[0].At) {
		t.Fatalf("status count %d since %v, first failure %v", last.Failures, last.FailingSince, reads[0].At)
	}
}

// Kills: a read that answers not resetting the run (the 10th failure would then be said on the 4th of a new run),
// and a reset that also forgets to allow a second episode's line.
func TestAnAnsweredWakeReadEndsTheRunAndANewEpisodeIsSaidAgain4135(t *testing.T) {
	p, _, ws, _ := wakePoller(t)
	events := recordEvents(p)
	var reads []delivery.WakeRead
	p.WakeStep = func(r delivery.WakeRead) { reads = append(reads, r) }
	ws.err = errors.New("unavailable")
	stepN(t, p, delivery.WakeFailureLimit-1)
	ws.err = nil
	step(t, p) // answers: the run ends at 9
	if last := reads[len(reads)-1]; last.Read != delivery.StepRead || last.Failures != 0 || !last.FailingSince.IsZero() {
		t.Fatalf("a read that answered must clear the run: %+v", last)
	}
	ws.err = errors.New("unavailable")
	stepN(t, p, delivery.WakeFailureLimit-1)
	if n := failingLines(events()); n != 0 {
		t.Fatalf("9 + 1 answered + 9 is not 10 in a row, but %d lines", n)
	}
	step(t, p)
	if n := failingLines(events()); n != 1 {
		t.Fatalf("the 10th of the new run says it: %d", n)
	}
	ws.err = nil
	step(t, p)
	ws.err = errors.New("unavailable")
	stepN(t, p, delivery.WakeFailureLimit)
	if n := failingLines(events()); n != 2 {
		t.Fatalf("a later episode is said again: %d lines", n)
	}
}

// Kills: counting "budget exhausted" as a failure. It answered, so it ends a run and never builds one.
func TestABudgetExhaustedAnswerIsNotAFailedWakeRead4135(t *testing.T) {
	p, _, ws, _ := wakePoller(t)
	events := recordEvents(p)
	var reads []delivery.WakeRead
	p.WakeStep = func(r delivery.WakeRead) { reads = append(reads, r) }
	ws.page = WakePage{BudgetExhausted: true}
	stepN(t, p, delivery.WakeFailureLimit+2)
	if n := failingLines(events()); n != 0 {
		t.Fatalf("%d failing lines for answers", n)
	}
	for _, r := range reads {
		if r.Failures != 0 {
			t.Fatalf("an answered read carries a failure count: %+v", r)
		}
	}
	ws.page = WakePage{}
	ws.err = errors.New("unavailable")
	stepN(t, p, delivery.WakeFailureLimit-1)
	ws.err, ws.page = nil, WakePage{BudgetExhausted: true}
	step(t, p) // the run of 9 ends here, so the failure after it starts at 1
	ws.err, ws.page = errors.New("unavailable"), WakePage{}
	step(t, p)
	if n := failingLines(events()); n != 0 {
		t.Fatalf("budget-exhausted in the middle must end the run: %d lines", n)
	}
}

// Kills: counting a read refused by scope. A wake-only scope refusal is not a failed read (it is the batch read's
// verdict to give), so it adds nothing to the run.
func TestAScopeRefusedWakeReadIsNotCounted4135(t *testing.T) {
	p, _, ws, _ := wakePoller(t)
	events := recordEvents(p)
	var reads []delivery.WakeRead
	p.WakeStep = func(r delivery.WakeRead) { reads = append(reads, r) }
	ws.err = ErrDeliveryScope
	stepN(t, p, delivery.WakeFailureLimit+2)
	if n := failingLines(events()); n != 0 || len(reads) != 0 {
		t.Fatalf("%d lines, %d wake reads reported", n, len(reads))
	}
}
