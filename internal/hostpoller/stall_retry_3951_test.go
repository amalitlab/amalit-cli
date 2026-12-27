package hostpoller

// hadron-cli#3951: a stall check that failed on a read or on the lock, and
// left no record, is tried again after the owner's wake has left the page:
// at most 2 more attempts, at least 60 s apart, none starting later than 5
// minutes after the first pass that no longer carried it.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
)

// scriptedVerifier answers VerifyStall from a list, then with the last entry.
type scriptedVerifier struct {
	mu      sync.Mutex
	results []verifyAnswer
	calls   int
}

type verifyAnswer struct {
	res delivery.StallResult
	err error
}

func (s *scriptedVerifier) VerifyStall(context.Context, delivery.StallCheck, delivery.Recipient) (delivery.StallResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.results[min(s.calls, len(s.results)-1)]
	s.calls++
	return a.res, a.err
}

func (s *scriptedVerifier) n() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// retryRig is a poller whose clock the test moves, with one alarm that
// rides the first page only.
type retryRig struct {
	p      *Poller
	ws     *fakeWakes
	src    *fakeStallSource
	v      *scriptedVerifier
	events func() []Event
	clock  time.Time
}

func newRetryRig(t *testing.T, results ...verifyAnswer) *retryRig {
	t.Helper()
	p, _, ws, _ := wakePoller(t)
	src := &fakeStallSource{window: 600 * time.Second, exempt: map[string]bool{}}
	v := &scriptedVerifier{results: results}
	p.EnableStallChecks(src, v)
	r := &retryRig{p: p, ws: ws, src: src, v: v, events: recordEvents(p), clock: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	p.now = func() time.Time { return r.clock }
	return r
}

// firstPass runs the pass whose page carries the alarm.
func (r *retryRig) firstPass(t *testing.T) {
	t.Helper()
	r.ws.page = WakePage{Wakes: []delivery.Wake{alarmWake("id-iris", "ev-1", 0, "stall.no-progress", "id-iris")}}
	step(t, r.p)
}

// later runs a pass d after the last move, with the alarm off the page.
func (r *retryRig) later(t *testing.T, d time.Duration) {
	t.Helper()
	r.clock = r.clock.Add(d)
	r.ws.page = WakePage{}
	step(t, r.p)
}

func (r *retryRig) said() bool {
	for _, e := range r.events() {
		if e.Kind == "stall-check-gave-up" {
			return true
		}
	}
	return false
}

var (
	woken      = verifyAnswer{res: delivery.StallResult{Verdict: delivery.StallWoken}}
	lockHeld   = verifyAnswer{err: errors.New("the worker's delivery lock is held")}
	unconfirm  = verifyAnswer{err: fmt.Errorf("lost: %w", delivery.ErrStallUnconfirmed)}
	repeatSeen = verifyAnswer{res: delivery.StallResult{Verdict: delivery.StallHeldUnconfirmed, Repeat: true}}
)

func TestAFailedStandingReadIsTriedAgainOnceTheWakeHasLeftThePage3951(t *testing.T) {
	r := newRetryRig(t, woken)
	r.src.exemptErr = errors.New("server down")
	r.firstPass(t)
	if r.v.n() != 0 {
		t.Fatal("nothing is verified on an unreadable standing")
	}
	r.src.exemptErr = nil
	r.later(t, 30*time.Second)
	if r.v.n() != 0 {
		t.Fatal("tried again before the 60 s were over")
	}
	r.later(t, 31*time.Second)
	if r.v.n() != 1 {
		t.Fatalf("verified %d times after the 60 s, want once", r.v.n())
	}
	r.later(t, 2*time.Minute)
	if r.v.n() != 1 {
		t.Fatal("a finished check is not retried")
	}
}

func TestAFailedWindowReadIsTriedAgainOnceTheWakeHasLeftThePage3951(t *testing.T) {
	r := newRetryRig(t, woken)
	r.src.windowErr = errors.New("server down")
	r.firstPass(t)
	r.src.windowErr = nil
	r.later(t, 61*time.Second)
	if r.v.n() != 1 {
		t.Fatalf("verified %d times, want once", r.v.n())
	}
}

func TestACheckBlockedByAnotherDeliveryIsTriedAgain3951(t *testing.T) {
	r := newRetryRig(t, lockHeld, woken)
	r.firstPass(t)
	if r.v.n() != 1 {
		t.Fatalf("first pass verified %d times", r.v.n())
	}
	r.later(t, 61*time.Second)
	if r.v.n() != 2 {
		t.Fatalf("verified %d times, want the retry", r.v.n())
	}
}

// Every read fails: two more attempts, 60 s apart, then one line and no more.
func TestARetryStopsAfterTwoMoreAttempts3951(t *testing.T) {
	r := newRetryRig(t, lockHeld)
	r.firstPass(t)
	r.later(t, 61*time.Second)
	r.later(t, 61*time.Second)
	if r.v.n() != 3 {
		t.Fatalf("verified %d times, want the first and two retries", r.v.n())
	}
	r.later(t, 61*time.Second)
	r.later(t, 61*time.Second)
	if r.v.n() != 3 {
		t.Fatalf("verified %d times, want no attempt after the second retry", r.v.n())
	}
	if !r.said() {
		t.Fatalf("no line said the attempts ran out: %+v", r.events())
	}
}

func TestNoRetryStartsLaterThanFiveMinutesAfterTheWakeLeft3951(t *testing.T) {
	r := newRetryRig(t, lockHeld)
	r.firstPass(t)
	r.later(t, 10*time.Second) // the first pass without the wake
	r.later(t, 5*time.Minute+time.Second)
	if r.v.n() != 1 {
		t.Fatalf("verified %d times, want none after the 5 minutes", r.v.n())
	}
	if !r.said() {
		t.Fatalf("no line said the retry ran out: %+v", r.events())
	}
}

// While the wake is still due the next pass tries again, as before; the
// retry budget is not spent on it.
func TestACheckThatFailsWhileTheWakeIsStillDueIsTriedOnTheNextPass3951(t *testing.T) {
	r := newRetryRig(t, lockHeld, lockHeld, lockHeld, woken)
	for range 3 {
		r.firstPass(t)
		r.clock = r.clock.Add(time.Second)
	}
	r.later(t, 61*time.Second)
	if r.v.n() != 4 {
		t.Fatalf("verified %d times, want 3 on the page and a retry after it", r.v.n())
	}
}

// Any record ends it: a verdict, a repeat of one, or a lost lock after SENDING.
func TestARecordedCheckIsNeverRetried3951(t *testing.T) {
	for name, first := range map[string]verifyAnswer{
		"a verdict":                 woken,
		"an earlier record":         repeatSeen,
		"unconfirmed after SENDING": unconfirm,
	} {
		t.Run(name, func(t *testing.T) {
			r := newRetryRig(t, first, woken)
			r.firstPass(t)
			r.later(t, 61*time.Second)
			r.later(t, 61*time.Second)
			if r.v.n() != 1 {
				t.Fatalf("verified %d times, want once", r.v.n())
			}
		})
	}
}

// The five minutes count from the first pass that no longer carries the
// alarm: an alarm back on the page starts them again.
func TestTheFiveMinutesRestartWhenTheAlarmIsDueAgain3951(t *testing.T) {
	r := newRetryRig(t, lockHeld, lockHeld, woken)
	r.firstPass(t)
	r.later(t, 10*time.Second)
	r.clock = r.clock.Add(4 * time.Minute)
	r.ws.page = WakePage{Wakes: []delivery.Wake{alarmWake("id-iris", "ev-1", 0, "stall.no-progress", "id-iris")}}
	step(t, r.p)
	r.later(t, 2*time.Minute)
	if r.v.n() != 3 {
		t.Fatalf("verified %d times, want the retry after the alarm was due again", r.v.n())
	}
}

// A retry that could not be queued does not count as an attempt and does not
// restart the 60 s (BLIND P2 at 8153ce9d).
func TestARetryThatWasNotQueuedIsNotSpent3951(t *testing.T) {
	r := newRetryRig(t, lockHeld, woken)
	r.firstPass(t)
	key := stallKey(stallTarget{workerID: "id-iris", alarmEventID: "ev-1"})
	r.p.mu.Lock()
	r.p.inFlight[key] = true
	r.p.mu.Unlock()
	e0 := *r.p.stallRetries.m["ev-1"]
	r.later(t, 61*time.Second)
	if r.v.n() != 1 {
		t.Fatalf("verified %d times while the chain was busy", r.v.n())
	}
	if e := r.p.stallRetries.m["ev-1"]; e.attempts != e0.attempts || !e.lastAttempt.Equal(e0.lastAttempt) {
		t.Fatalf("the unqueued retry kept attempts %d at %s, want %d at %s", e.attempts, e.lastAttempt, e0.attempts, e0.lastAttempt)
	}
	r.p.mu.Lock()
	delete(r.p.inFlight, key)
	r.p.mu.Unlock()
	r.later(t, time.Second)
	if r.v.n() != 2 {
		t.Fatalf("verified %d times, want the retry on the next pass", r.v.n())
	}
}

// blockChain holds the worker's job chain until the returned func is called,
// as another job (a start, an end, a wake) would.
func (r *retryRig) blockChain() (release func()) {
	ch := make(chan struct{})
	r.p.mu.Lock()
	r.p.tails["id-iris"] = ch
	r.p.mu.Unlock()
	return func() { close(ch) }
}

// The five minutes bind when the retry starts, not when it is queued (LOCAL
// P2 at 57538887).
func TestARetryQueuedInTimeButStartedLateIsDropped3951(t *testing.T) {
	r := newRetryRig(t, lockHeld, woken)
	r.firstPass(t)
	r.clock = r.clock.Add(10 * time.Second)
	r.ws.page = WakePage{}
	step(t, r.p) // the first pass without the wake
	r.clock = r.clock.Add(61 * time.Second)
	release := r.blockChain()
	if err := r.p.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.clock = r.clock.Add(6 * time.Minute)
	release()
	r.p.Wait()
	if r.v.n() != 1 {
		t.Fatalf("verified %d times, want the late retry dropped", r.v.n())
	}
	if !r.said() {
		t.Fatalf("no line said the retry ran out: %+v", r.events())
	}
}

// Whether this host still holds the worker is resolved when the retry starts.
func TestARetryForAWorkerNoLongerOnThisHostIsDropped3951(t *testing.T) {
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
	if r.v.n() != 1 {
		t.Fatalf("verified %d times, want none for a worker this host no longer holds", r.v.n())
	}
	if r.entries() != 0 {
		t.Fatal("the dropped retry was not settled")
	}
}

// A retry that was not queued gives its attempt back (QA P3 at 57538887).
func TestAnUnqueuedRetryKeepsBothAttempts3951(t *testing.T) {
	r := newRetryRig(t, lockHeld)
	r.firstPass(t)
	key := stallKey(stallTarget{workerID: "id-iris", alarmEventID: "ev-1"})
	r.p.mu.Lock()
	r.p.inFlight[key] = true
	r.p.mu.Unlock()
	r.later(t, 61*time.Second)
	r.p.mu.Lock()
	delete(r.p.inFlight, key)
	r.p.mu.Unlock()
	r.later(t, time.Second)
	r.later(t, 61*time.Second)
	if r.v.n() != 3 {
		t.Fatalf("verified %d times, want the first and both retries", r.v.n())
	}
}
