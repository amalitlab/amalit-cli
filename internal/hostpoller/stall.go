package hostpoller

// Verify-then-wake in the host poller (hadron-cli#3740). A due TASK wake
// whose reason is a stall or dark-worker alarm about a worker this host
// holds sends the poller to that worker's own terminal: it is woken only
// when it really looks stalled. The alarm's own wake, to the owner chain,
// is delivered unchanged (cor:agt:050:19). MENTION, TICK and STOP reasons
// never start a check.
//
// The poller types through its own delivery path with the host key
// (cor:agt:100:05); it runs no `team push` and needs no worker session.
// It posts nothing anywhere: the verdict stays on this host.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
)

// StallSource reads, with the host key, what a stall check needs from the
// server: the App's hostAlarmWindowSeconds and whether a worker is in the
// skip set.
type StallSource interface {
	AlarmWindow(ctx context.Context) (time.Duration, error)
	StallExempt(ctx context.Context, workerID string) (bool, error)
}

// StallVerifier checks one worker for one alarm; *delivery.Deliverer is one.
type StallVerifier interface {
	VerifyStall(ctx context.Context, c delivery.StallCheck, r delivery.Recipient) (delivery.StallResult, error)
}

// EnableStallChecks turns verify-then-wake on. It runs only inside the
// wake step, so only while wakes are on.
func (p *Poller) EnableStallChecks(src StallSource, v StallVerifier) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stallSource, p.stallVerifier = src, v
}

// StallAlarm reports whether an alarm type starts a check: every stall.*
// alarm and the dark-worker alarm. Others (lead cadence, saturation, a
// stuck relaunch...) never do.
func StallAlarm(alarmType string) bool {
	return strings.HasPrefix(alarmType, "stall.") || alarmType == "alarm.dark-worker"
}

// stallTarget is one alarm to verify against one worker.
type stallTarget struct {
	alarmEventID string
	workerID     string
}

// stallTargets are the checks a page of wakes asks for, one per alarm
// event: the same alarm rides the wake of every chain position it woke.
func stallTargets(wakes []delivery.Wake) []stallTarget {
	var out []stallTarget
	seen := map[string]bool{}
	for _, w := range wakes {
		for _, r := range w.Reasons {
			t := r.Task
			// A reason without a subject resolves to no worker of this host
			// and is skipped there: it is never guessed from the task.
			if r.Kind != delivery.WakeTask || t == nil || t.Event != "alarm" || t.EventID == "" ||
				!StallAlarm(t.AlarmType) || seen[t.EventID] {
				continue
			}
			seen[t.EventID] = true
			out = append(out, stallTarget{alarmEventID: t.EventID, workerID: t.SubjectWorkerID})
		}
	}
	return out
}

// stallStep queues one check per stall alarm about a worker this host
// holds, on that worker's chain, after the step's wakes. A worker of
// another host is not this host's to check, and is skipped silently.
func (p *Poller) stallStep(ctx context.Context, wakes []delivery.Wake) {
	p.mu.Lock()
	src, v := p.stallSource, p.stallVerifier
	p.mu.Unlock()
	if src == nil || v == nil {
		return
	}
	onPage := map[string]bool{}
	for _, t := range stallTargets(wakes) {
		onPage[t.alarmEventID] = true
		r, miss := p.resolveRecipient(t.workerID)
		if miss != missNone {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		p.queueStallCheck(ctx, src, v, t, r)
	}
	p.retryStallChecks(ctx, src, v, onPage)
}

func (p *Poller) queueStallCheck(ctx context.Context, src StallSource, v StallVerifier, t stallTarget, r delivery.Recipient) bool {
	return p.enqueue(t.workerID, stallKey(t), func() { p.checkStall(ctx, src, v, t, r) })
}

// stallKey is the queue key of a check and of its retries: one alarm on one
// worker is one job at a time (hadron-cli#3971).
func stallKey(t stallTarget) string {
	return fmt.Sprintf("stall:%s:%s", t.workerID, t.alarmEventID)
}

// stallReadTimeout bounds each server read a check makes, the standing read inside
// the delivery lock included (hadron-cli#3971; the check carries it there as
// StallCheck.ReadTimeout): a read that does not answer fails the check, which is then
// tried again like any other read failure. 30 s: a read that is merely slow still
// answers, and one that is not is cut off before a wake that is due waits longer; the
// three reads can hold a worker's chain about 90 s in the worst case, never more. A
// variable so a test can shorten it.
var stallReadTimeout = delivery.StallReadTimeout

// stallRead runs one bounded read of a check.
func stallRead[T any](ctx context.Context, read func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, stallReadTimeout)
	defer cancel()
	return read(ctx)
}

// A check that failed on a read or on the lock left no record. While its
// wake is still due the next pass tries it again. Once the owner's wake is
// acknowledged the alarm is no longer on the page, so the poller keeps the
// check itself and tries it again, bounded (hadron-cli#3951; no spec sets
// these numbers): at most stallRetryAttempts more attempts, at least
// stallRetryEvery apart, none starting later than stallRetryWithin after the
// first pass that no longer carried the alarm. It lives in memory only: a
// restart drops it. A record of any kind ends it (cor:agt:050:19).
//
// Retries run only on a pass that read the wakes (stallStep is the wake step's
// last act), and the five minutes count from the first such pass that no longer
// carried the alarm: a wake-read outage pauses them and spends none of the bound
// (hadron-cli#3971, decided: kept). A retry is the same check as the first try, so it
// can type the wake into the worker's terminal; what it never does is write an alarm's
// state on the server (it reads the App's window and the worker's standing and nothing
// else), so it can neither clear nor acknowledge a server stall alarm (cor:agt:050:14).
// It stays paused in an outage because, with the wakes unreadable, the host cannot
// tell whether the alarm's own wake is still due: a retry then risks a false wake.
const (
	stallRetryAttempts = 2
	stallRetryEvery    = 60 * time.Second
	stallRetryWithin   = 5 * time.Minute
)

// queueStallRetry queues a retry. The bound and the host's hold on the worker
// are judged again when the job starts: it may have waited behind another job
// on the worker's chain (hadron-cli#3951).
func (p *Poller) queueStallRetry(ctx context.Context, src StallSource, v StallVerifier, t stallTarget) bool {
	return p.enqueue(t.workerID, stallKey(t), func() {
		if !p.stallRetryStillDue(t) {
			return
		}
		r, miss := p.resolveRecipient(t.workerID)
		if miss != missNone {
			// Dropped, and said: like every other end of a check without a record.
			p.stallSettled(t)
			p.log("stall-check-dropped", "", "", "", fmt.Sprintf("a stall check for worker %s, alarm %s, was not retried: its worker is %s; no verdict is recorded", t.workerID, t.alarmEventID, miss))
			return
		}
		p.checkStall(ctx, src, v, t, r)
	})
}

// stallRetryStillDue reports whether a retry that is starting is still
// inside its bound; past it, the entry is dropped with its one line.
func (p *Poller) stallRetryStillDue(t stallTarget) bool {
	rs := &p.stallRetries
	rs.mu.Lock()
	e := rs.m[t.alarmEventID]
	late := e != nil && !e.offPageSince.IsZero() && p.now().Sub(e.offPageSince) > stallRetryWithin
	if e == nil || late {
		delete(rs.m, t.alarmEventID)
	}
	rs.mu.Unlock()
	if late {
		p.log("stall-check-gave-up", "", "", "", "a stall check was not retried within "+stallRetryWithin.String()+" of its wake leaving; no verdict is recorded")
	}
	return e != nil && !late
}

// stallRetry is one failed check waiting to be tried again.
type stallRetry struct {
	target stallTarget
	// offPageSince is the first pass that no longer carried the alarm, zero
	// while it is still due. lastAttempt is when the check last failed.
	offPageSince, lastAttempt time.Time
	attempts                  int
}

type stallRetries struct {
	mu sync.Mutex
	m  map[string]*stallRetry
}

// stallFailed notes that a check failed with no record.
func (p *Poller) stallFailed(t stallTarget) {
	rs := &p.stallRetries
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.m == nil {
		rs.m = map[string]*stallRetry{}
	}
	e := rs.m[t.alarmEventID]
	if e == nil {
		e = &stallRetry{target: t}
		rs.m[t.alarmEventID] = e
	}
	e.lastAttempt = p.now()
	if e.attempts >= stallRetryAttempts {
		delete(rs.m, t.alarmEventID)
		p.log("stall-check-gave-up", "", "", "", "a stall check failed on every retry; no verdict is recorded")
	}
}

// stallSettled drops the retry of a check that ended in a record or in an
// error that never retries.
func (p *Poller) stallSettled(t stallTarget) {
	p.stallRetries.mu.Lock()
	delete(p.stallRetries.m, t.alarmEventID)
	p.stallRetries.mu.Unlock()
}

// retryStallChecks queues the retries due this pass; onPage holds the
// alarms the page still carries.
func (p *Poller) retryStallChecks(ctx context.Context, src StallSource, v StallVerifier, onPage map[string]bool) {
	rs := &p.stallRetries
	now := p.now()
	type due struct {
		target          stallTarget
		previousAttempt time.Time
	}
	var queue []due
	rs.mu.Lock()
	for id, e := range rs.m {
		if onPage[id] {
			e.offPageSince = time.Time{}
			continue
		}
		if e.offPageSince.IsZero() {
			e.offPageSince = now
		}
		if now.Sub(e.offPageSince) > stallRetryWithin {
			delete(rs.m, id)
			p.log("stall-check-gave-up", "", "", "", "a stall check was not retried within "+stallRetryWithin.String()+" of its wake leaving; no verdict is recorded")
			continue
		}
		if now.Sub(e.lastAttempt) < stallRetryEvery {
			continue
		}
		queue = append(queue, due{e.target, e.lastAttempt})
		e.attempts++
		e.lastAttempt = now
	}
	rs.mu.Unlock()
	for _, d := range queue {
		if ctx.Err() != nil || !p.queueStallRetry(ctx, src, v, d.target) {
			// Not started: it does not count as an attempt.
			rs.mu.Lock()
			if e := rs.m[d.target.alarmEventID]; e != nil {
				e.attempts--
				e.lastAttempt = d.previousAttempt
			}
			rs.mu.Unlock()
		}
	}
}

// checkStall runs on the subject's chain, so the server reads it makes
// never hold up the poller's step. A check that fails before any record is
// tried again (see stallRetry).
func (p *Poller) checkStall(ctx context.Context, src StallSource, v StallVerifier, t stallTarget, r delivery.Recipient) {
	window, err := stallRead(ctx, src.AlarmWindow)
	if err != nil || window <= 0 {
		// Without the window nothing is judged: no verdict.
		p.log("stall-check-failed", "", "", "", "reading the App's alarm window failed: "+diagnostic(err))
		p.stallFailed(t)
		return
	}
	exempt, err := stallRead(ctx, func(c context.Context) (bool, error) { return src.StallExempt(c, t.workerID) })
	if err != nil {
		// Unknown standing: nothing typed, no verdict.
		p.log("stall-check-failed", "", "", "", "reading the worker's standing failed: "+diagnostic(err))
		p.stallFailed(t)
		return
	}
	res, err := v.VerifyStall(ctx, delivery.StallCheck{AlarmEventID: t.alarmEventID, Window: window, Exempt: exempt, Standing: src, ReadTimeout: stallReadTimeout}, r)
	if err != nil {
		p.log("stall-check-failed", "", "", "", "verifying a stall alarm failed: "+diagnostic(err))
		if errors.Is(err, delivery.ErrStallUnconfirmed) {
			// SENDING is recorded: never retried.
			p.stallSettled(t)
			return
		}
		p.stallFailed(t)
		return
	}
	p.stallSettled(t)
	if res.Repeat {
		return
	}
	p.log("stall-verified", "", "", string(res.Verdict), "a stall alarm was checked against the worker's terminal")
}

// WorkerStanding is what the skip set reads about one worker: its row in
// this host's desired state, plus its wake standing (cor:agt:080:11).
type WorkerStanding struct {
	// Listed: the worker has a row in this host's desired state. A worker
	// without one is not this host's to wake.
	Listed bool
	// Reason and WouldBeReason are the row's DesiredStateReason codes.
	Reason, WouldBeReason string
	// ShortLived: the worker's Agent is SHORT_LIVED.
	ShortLived bool
	// OpenSession: the row names an open session.
	OpenSession bool
	// Dormant and WakePaused are the worker's wake standing (cor:agt:080:07,
	// :03).
	Dormant, WakePaused bool
}

// exemptReasons are the desired-state reasons that put a worker in the
// skip set: cor:agt:080:11's retired worker, the PAUSED, HALTED and
// LEAVE_ALONE cases the relaunch report already treats as exempt, the App's
// team pause, a reset in progress (its host is relaunching it), and a
// short-lived worker with no open task (desired STOPPED).
var exemptReasons = map[string]bool{
	string(gen.DesiredStateReasonRetired): true, string(gen.DesiredStateReasonPaused): true,
	string(gen.DesiredStateReasonHalted): true, string(gen.DesiredStateReasonLeaveAlone): true,
	string(gen.DesiredStateReasonTeamPaused): true, string(gen.DesiredStateReasonResetting): true,
	reasonNoOpenTask: true,
}

// StallExemptStanding reports whether a worker is in the skip set. Under
// LEAVE_ALONE or SWEEP_OFF the row's reason masks the underlying one, so
// WouldBeReason is read too.
func StallExemptStanding(s WorkerStanding) bool {
	switch {
	case !s.Listed, s.Dormant, s.WakePaused:
		return true
	case exemptReasons[s.Reason], exemptReasons[s.WouldBeReason]:
		return true
	case s.ShortLived && !s.OpenSession:
		return true
	}
	return false
}

// HostID is the host id saved at the last registration, "" before one.
// Verify-then-wake's server reads name it (hadron-cli#3740).
func (p *Poller) HostID() string { return p.state.RegisteredHostID() }
