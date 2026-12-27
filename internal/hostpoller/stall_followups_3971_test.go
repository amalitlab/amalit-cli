package hostpoller

// hadron-cli#3971: the follow-ups of the #3967 reviews: a dropped retry is said, a
// wake-read outage pauses retries without spending their bound, and every server read
// of a check has a deadline.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
)

func (r *retryRig) entries() int {
	r.p.stallRetries.mu.Lock()
	defer r.p.stallRetries.mu.Unlock()
	return len(r.p.stallRetries.m)
}

// entry is the retry kept for the rig's alarm, or a failed test when there is none.
func (r *retryRig) entry(t *testing.T) stallRetry {
	t.Helper()
	r.p.stallRetries.mu.Lock()
	defer r.p.stallRetries.mu.Unlock()
	e := r.p.stallRetries.m["ev-1"]
	if e == nil {
		t.Fatal("no retry is kept for the alarm")
	}
	return *e
}

// hold marks the alarm's check as already queued, as a job still waiting on the chain
// would be; the returned func clears it.
func (r *retryRig) hold() (clear func()) {
	key := stallKey(stallTarget{workerID: "id-iris", alarmEventID: "ev-1"})
	r.p.mu.Lock()
	r.p.inFlight[key] = true
	r.p.mu.Unlock()
	return func() {
		r.p.mu.Lock()
		delete(r.p.inFlight, key)
		r.p.mu.Unlock()
	}
}

func (r *retryRig) saidKind(kind string) bool {
	for _, e := range r.events() {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

// A retry whose worker no longer resolves when it starts is dropped with a line, like
// every other end of a check without a record (QA F1, AT0.14589.1.3).
func TestADroppedRetryIsSaidAndSettled3971(t *testing.T) {
	r := newRetryRig(t, lockHeld, woken)
	r.firstPass(t)
	r.clock = r.clock.Add(61 * time.Second)
	r.ws.page = WakePage{}
	release := r.blockChain()
	if err := r.p.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.p.mu.Lock()
	delete(r.p.workerRefs, "id-iris")
	r.p.mu.Unlock()
	release()
	r.p.Wait()
	if !r.saidKind("stall-check-dropped") {
		t.Fatalf("no line said the retry was dropped: %+v", r.events())
	}
	if r.entries() != 0 {
		t.Fatal("the dropped retry was not settled")
	}
}

// Retries run only on a pass that read the wakes: a wake-read outage pauses them and
// spends none of the five minutes, and a retry never writes an alarm's state on the
// server (it has no way to: a verifier and two reads are all it holds). Decided in
// #3971 and pinned here (the binding of the FIT on the issue).
func TestAWakeReadOutagePausesRetriesAndSpendsNoneOfTheBound3971(t *testing.T) {
	r := newRetryRig(t, lockHeld, woken)
	r.firstPass(t)
	if r.v.n() != 1 {
		t.Fatalf("verified %d times on the first pass", r.v.n())
	}
	r.ws.err = errors.New("server down")
	for range 12 { // twelve minutes of failed reads
		r.clock = r.clock.Add(time.Minute)
		step(t, r.p)
	}
	if r.v.n() != 1 {
		t.Fatalf("verified %d times during the outage, want the retry paused", r.v.n())
	}
	if r.said() {
		t.Fatal("the outage spent the bound: the retry was given up")
	}
	r.ws.err = nil
	r.later(t, time.Second) // the first pass that read the wakes and no longer carried the alarm
	if r.v.n() != 2 {
		t.Fatalf("verified %d times, want the retry once the wakes read again", r.v.n())
	}
}

// firstPassNoFatal is firstPass for a goroutine other than the test's, where t.Fatal may
// not be called: a failed Step shows in what the test asserts after it.
func (r *retryRig) firstPassNoFatal() {
	r.ws.page = WakePage{Wakes: []delivery.Wake{alarmWake("id-iris", "ev-1", 0, "stall.no-progress", "id-iris")}}
	_ = r.p.Step(context.Background())
	r.p.Wait()
}

// hangingSource answers no read until its context ends.
type hangingSource struct{ window, standing bool }

func (h hangingSource) AlarmWindow(ctx context.Context) (time.Duration, error) {
	if h.window {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	return 600 * time.Second, nil
}

func (h hangingSource) StallExempt(ctx context.Context, _ string) (bool, error) {
	if h.standing {
		<-ctx.Done()
		return false, ctx.Err()
	}
	return false, nil
}

// Each server read of a check has a deadline (BLIND F5 at 8153ce9d on #3967): one that
// does not answer fails the check, which is tried again as any read failure is.
func TestAServerReadOfACheckThatDoesNotAnswerIsCutOff3971(t *testing.T) {
	old := stallReadTimeout
	stallReadTimeout = 20 * time.Millisecond
	t.Cleanup(func() { stallReadTimeout = old })
	for name, src := range map[string]hangingSource{"the window": {window: true}, "the standing": {standing: true}} {
		t.Run(name, func(t *testing.T) {
			r := newRetryRig(t, woken)
			r.p.EnableStallChecks(src, r.v)
			done := make(chan struct{})
			go func() { defer close(done); r.firstPassNoFatal() }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("a read with no answer held the worker's chain")
			}
			if !r.saidKind("stall-check-failed") {
				t.Fatalf("no line said the check failed: %+v", r.events())
			}
			if r.v.n() != 0 {
				t.Fatal("nothing is verified on an unread window or standing")
			}
			if r.entries() != 1 {
				t.Fatal("the failed check is not kept for a retry")
			}
		})
	}
}

// A retry that could not be queued gives back both its attempt and its time, also when
// the poller is stopping (the ctx.Err() branch of the restore), not only when the chain
// is busy; and it is tried on a later pass.
func TestARetryNotStartedBecauseThePollerIsStoppingKeepsItsAttempt3971(t *testing.T) {
	r := newRetryRig(t, lockHeld, woken)
	r.firstPass(t)
	before := r.entry(t)
	r.clock = r.clock.Add(61 * time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r.p.retryStallChecks(ctx, r.src, r.v, map[string]bool{})
	r.p.Wait()
	got := r.entry(t)
	if got.attempts != before.attempts || !got.lastAttempt.Equal(before.lastAttempt) {
		t.Fatalf("attempts %d at %s, want %d at %s given back", got.attempts, got.lastAttempt, before.attempts, before.lastAttempt)
	}
	if r.v.n() != 1 {
		t.Fatalf("verified %d times; a stopping poller starts no retry, so the count stays at the first try (1)", r.v.n())
	}
	r.later(t, time.Second)
	if r.v.n() != 2 {
		t.Fatalf("verified %d times, want the given-back retry on the next pass", r.v.n())
	}
}

// The poller's read bound reaches the in-lock standing read too: the check carries it
// (hadron-cli#4558), so one knob bounds all three reads.
func TestTheCheckCarriesTheReadBoundToTheInLockRead4558(t *testing.T) {
	old := stallReadTimeout
	stallReadTimeout = 7 * time.Second
	t.Cleanup(func() { stallReadTimeout = old })
	r := newRetryRig(t, woken)
	fv := &fakeStallVerifier{}
	r.p.EnableStallChecks(r.src, fv)
	r.firstPass(t)
	if len(fv.calls) != 1 || fv.calls[0].check.ReadTimeout != 7*time.Second {
		t.Fatalf("the check carried %+v, want the poller's 7 s read bound", fv.calls)
	}
}

// A dropped retry's line names the worker, the alarm and why the worker is missing.
func TestADroppedRetrySaysWhichWorkerAlarmAndWhy4558(t *testing.T) {
	r := newRetryRig(t, lockHeld, woken)
	r.firstPass(t)
	r.clock = r.clock.Add(61 * time.Second)
	r.ws.page = WakePage{}
	release := r.blockChain()
	if err := r.p.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.p.mu.Lock()
	delete(r.p.workerRefs, "id-iris")
	r.p.mu.Unlock()
	release()
	r.p.Wait()
	var detail string
	for _, e := range r.events() {
		if e.Kind == "stall-check-dropped" {
			detail = e.Detail
		}
	}
	for _, want := range []string{"id-iris", "ev-1", "not registered on this host"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("the line %q lacks %q", detail, want)
		}
	}
}
