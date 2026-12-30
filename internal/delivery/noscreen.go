package delivery

import (
	"sync"
	"time"
)

// cli#2678 (slice c of #2675): the no-screen fallback SURFACES a worker whose
// terminal gives no screen; it never types into it. A family-mismatch hold
// (cli#4017) counts the same way. A wake held as screen-unknown
// is held for a reason that is not a mistake: a dialog leaves no trace in the
// transcript and Orca's tui-idle is satisfied by one, so no retry and no proof
// short of a rendered screen makes typing safe (ruled: Peter #122249, Hugo
// #122255). The tracker below only WATCHES the events delivery already emits; it
// holds no Orca handle, so it cannot type, resize, kill or relaunch.

// The NoScreen* constants below serve two episodes with one clock: the
// no-screen hold (screen-unknown, family-mismatch) and the draft hold
// (cli#3782, #4619). They keep their names because they are the same limits by
// design (a draft hold is reported at the same threshold, gap and retry), and a
// second set would let the two drift apart.
const (
	// NoScreenAfter is how long a worker's wakes must be held (either reason),
	// continuously, before one event is recorded for the episode.
	NoScreenAfter = 15 * time.Minute
	// NoScreenGap is how long without such a hold ends an episode on
	// its own: the wake is no longer pending, so nothing is left to surface.
	NoScreenGap = 5 * time.Minute
	// NoScreenRetry is how long a failed report waits before the next attempt,
	// so a server that refuses or is down is not asked every cycle.
	NoScreenRetry = 5 * time.Minute
)

// HoldEpisode is one worker's run of holds of one kind (no-screen, or draft
// since cli#3782: one shape serves both trackers), as recorded when
// it crosses NoScreenAfter. It is codes, ids and counts only: never screen text.
type HoldEpisode struct {
	Worker, WorkerID string
	// Terminal is Orca's handle for the held terminal, so a person can open that
	// exact terminal. Empty when no hold named one.
	Terminal string
	// HeldSince is when the episode's first hold happened.
	HeldSince time.Time
	// Pending is how many distinct wakes or chat batches were held in the episode.
	Pending int
	// Reason is the newest hold's: screen-unknown or family-mismatch.
	Reason string
}

// endsNoScreen is the one rule for when an event shows a worker's screen was
// read again, so its episode is over: a delivery, a reconcile, a deferral, or a
// hold of any other reason. Skipped and failed events say nothing about the
// screen and leave an episode as it is. The tracker and the status book share it.
func endsNoScreen(e Event) bool { return endsHold(e, noScreenHold) }

// endsHold is endsNoScreen for any set of hold reasons: an event that is not a
// hold of that set but shows the screen was read (cli#3782: the draft episode).
func endsHold(e Event, match func(string) bool) bool {
	switch e.Kind {
	case Delivered, Reconciled, Deferred:
		return true
	case Held:
		return !match(e.Reason)
	}
	return false
}

// noScreenHold reports whether a hold reason counts toward a no-screen episode.
// A family mismatch does (cli#4017): the worker still gets no wakes.
func noScreenHold(reason string) bool {
	return reason == HoldScreenUnknown || reason == HoldFamilyMismatch
}

// HoldTracker (the no-screen tracker, and with Match the draft tracker) turns delivery events into at most one HoldEpisode per
// worker per episode. An episode ends by endsNoScreen, or when no such
// hold arrives for NoScreenGap. Fire returning an error leaves the episode
// unrecorded: the next hold after NoScreenRetry tries again; a nil return records
// it for good. While a Fire is in flight no second one starts. Active, when set,
// is called on every later hold of a recorded episode with its current count, so
// the status stays current. The state is in memory: a restart inside an episode
// records it again after another NoScreenAfter. Safe for concurrent Observe calls.
type HoldTracker struct {
	Fire   func(HoldEpisode) error
	Active func(HoldEpisode)
	// Match says which hold reasons count toward an episode; nil is the
	// no-screen set (screen-unknown, family-mismatch). The draft hold uses its
	// own tracker with a Match of HoldDraft alone (cli#3782).
	Match func(reason string) bool

	mu  sync.Mutex
	eps map[string]*noScreenState
}

type noScreenState struct {
	HoldEpisode
	lastHeld time.Time
	retryAt  time.Time
	spans    map[string]bool
	fired    bool
	inFlight bool
}

func (t *HoldTracker) match(reason string) bool {
	if t.Match != nil {
		return t.Match(reason)
	}
	return noScreenHold(reason)
}

// Observe feeds one delivery event.
func (t *HoldTracker) Observe(e Event) {
	if e.WorkerID == "" {
		return
	}
	t.mu.Lock()
	if t.eps == nil {
		t.eps = map[string]*noScreenState{}
	}
	if e.Kind != Held || !t.match(e.Reason) {
		if endsHold(e, t.match) {
			delete(t.eps, e.WorkerID) // a screen was read: today's rules apply
		}
		t.mu.Unlock()
		return
	}
	s := t.eps[e.WorkerID]
	if s != nil && e.Time.Sub(s.lastHeld) > NoScreenGap {
		s = nil // the wake that started it is gone
	}
	if s == nil {
		s = &noScreenState{spans: map[string]bool{}}
		s.Worker, s.WorkerID, s.HeldSince = e.Worker, e.WorkerID, e.Time
		t.eps[e.WorkerID] = s
	}
	s.lastHeld = e.Time
	s.Reason = e.Reason
	if e.Terminal != "" {
		s.Terminal = e.Terminal
	}
	s.spans[e.Span] = true
	s.Pending = len(s.spans)
	ep := s.HoldEpisode
	switch {
	case t.Fire == nil:
		t.mu.Unlock()
	case s.fired:
		t.mu.Unlock()
		if t.Active != nil {
			t.Active(ep)
		}
	case s.inFlight || e.Time.Sub(s.HeldSince) < NoScreenAfter || e.Time.Before(s.retryAt):
		t.mu.Unlock()
	default:
		s.inFlight = true
		t.mu.Unlock()
		err := t.Fire(ep)
		t.mu.Lock()
		if t.eps[e.WorkerID] == s {
			s.inFlight = false
			if err == nil {
				s.fired = true
			} else {
				s.retryAt = e.Time.Add(NoScreenRetry)
			}
		}
		t.mu.Unlock()
	}
}
