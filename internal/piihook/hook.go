// Package piihook is the pre-tool hook of a worker's session that records its
// access to personal data (hadron-cli#3792, hadron-server#6321). Before a tool
// call runs, it checks the call against the App's list and posts one row per
// listed path or tool. It records; it never decides about the call, so nothing
// here can fail or delay it past a fixed bound, and it never holds content.
package piihook

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

const (
	// MissedRowRetryWindow is how long a row that could not be posted is
	// retried before it is dropped and only counted.
	MissedRowRetryWindow = 4 * time.Hour
	// ListPoll is how old the list may be before it is read again.
	ListPoll = 5 * time.Minute

	maxQueuedRows = 1000
	maxGapCount   = 1_000_000 // the server's bound on one gap row
	// maxDrain bounds the waiting rows one tool call sends.
	maxDrain = 25
	// budget bounds one run's requests and lock waits together, requestTimeout
	// each request. What happened by then may still be saved, once, for at most
	// lockWait. The installed hook's own timeout is longer (hostpoller.piiHookTimeout).
	budget         = 5 * time.Second
	requestTimeout = 3 * time.Second
	lockWait       = 2 * time.Second
	listRetry      = 30 * time.Second
	firstBackoff   = 15 * time.Second
	maxBackoff     = 5 * time.Minute
)

// Row is one access, as sent.
type Row struct {
	SessionID string `json:"sessionId"`
	Harness   string `json:"harness"`
	Tool      string `json:"tool"`
	Path      string `json:"path,omitempty"`
	Revision  int    `json:"revision"`
}

// Gap says that Count accesses were not posted when they happened.
type Gap struct {
	SessionID, Harness string
	Count              int
	First, Last        time.Time
}

// Refusal is a post the server did not accept. Retry says the same row may
// succeed later; After is how long the server asked to wait.
type Refusal struct {
	Code  string
	Retry bool
	After time.Duration
}

func (r *Refusal) Error() string { return r.Code }

// Hook is one worktree's bound session.
type Hook struct {
	Dir                        string // the binding's directory
	Root                       string // the worktree
	Server                     string // the API the session is bound on
	AppID, WorkerID, SessionID string
	Harness                    string
	Now                        func() time.Time
	List                       func(ctx context.Context) (List, error)
	Access                     func(ctx context.Context, r Row) error
	Gap                        func(ctx context.Context, g Gap) error
}

// Notice logs text in dir once per session.
func Notice(dir, session, key, text string) {
	store{dir: dir, now: time.Now}.notice(context.Background(), session, key, text)
}

// Record handles one tool call.
func (h *Hook) Record(ctx context.Context, c Call) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	s := store{dir: h.Dir, now: h.Now}
	list := h.list(ctx, s)
	switch {
	case list == nil:
	case list.Revision == 0:
		s.notice(ctx, h.SessionID, "no-list", "this App has no personal-data access list; nothing is recorded")
	default:
		paths, record, unchecked := list.paths(ctx, c, func(p string) string { return PathOf(h.Root, c.Cwd, p) })
		if unchecked > 0 {
			s.log("%d path(s) were not checked: the time for one call was over", unchecked)
		}
		if record && len(paths) == 0 {
			paths = []string{""}
		}
		rows := make([]Row, 0, len(paths))
		for _, p := range paths {
			rows = append(rows, Row{SessionID: h.SessionID, Harness: h.Harness, Tool: c.Tool, Path: p, Revision: list.Revision})
		}
		// With the queue locked there is nothing to gain from waiting for it again.
		if !h.post(ctx, s, rows) {
			return
		}
	}
	h.drain(ctx, s)
}

// list is the App's list, at most ListPoll old while the server answers. When
// it does not, the last list read for this App still applies; nil means none
// was ever read, and then no call can be checked.
func (h *Hook) list(ctx context.Context, s store) *List {
	c, now := s.readCache(), h.Now()
	var last *List
	mine := c.Server == h.Server && c.AppID == h.AppID
	if mine {
		last = c.List
	}
	age := now.Sub(c.FetchedAt)
	if last != nil && c.SessionID == h.SessionID && age >= 0 && age < ListPoll {
		return last
	}
	if wait := c.RetryAt.Sub(now); mine && wait > 0 && wait <= listRetry {
		return last
	}
	rctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	got, err := h.List(rctx)
	if err != nil {
		s.changeCache(ctx, func(c *cache) {
			if c.Server != h.Server || c.AppID != h.AppID {
				*c = cache{Server: h.Server, AppID: h.AppID, Notices: c.Notices}
			}
			c.RetryAt = now.Add(listRetry)
		})
		text := "the access list could not be read (" + refusal(err).Code + "); "
		if last == nil {
			text += "tool calls are not checked until it can be"
		} else {
			text += "the last one read still applies"
		}
		s.notice(ctx, h.SessionID, "list-unavailable", text)
		return last
	}
	s.changeCache(ctx, func(c *cache) {
		c.Server, c.AppID, c.SessionID, c.List, c.FetchedAt, c.RetryAt = h.Server, h.AppID, h.SessionID, &got, now, time.Time{}
	})
	return &got
}

func refusal(err error) *Refusal {
	var r *Refusal
	if errors.As(err, &r) {
		return r
	}
	return &Refusal{Code: "no answer", Retry: true}
}

// owns reports whether the queue is of this server, App and worker.
func (h *Hook) owns(q *queue) bool {
	return q.Server == h.Server && q.AppID == h.AppID && q.WorkerID == h.WorkerID
}

// queue changes the queue of this server, App and worker. One another left in
// the same worktree is dropped: its rows are not this session's to send.
func (h *Hook) queue(ctx context.Context, s store, fn func(*queue)) error {
	return s.changeQueue(ctx, func(q *queue) func(*queue) bool {
		if !h.owns(q) && !q.empty() {
			if len(q.Rows) > 0 {
				s.log("dropped %d unsent row(s) of another App, worker or server", len(q.Rows))
			}
			*q = queue{Taken: q.Taken} // the files it took in are still not to be taken again
		}
		q.Server, q.AppID, q.WorkerID = h.Server, h.AppID, h.WorkerID
		if q.NextID == 0 {
			// A queue that starts again must not reuse the ids a marker set
			// aside for the one before it names.
			q.NextID = int(h.Now().UnixMilli())
		}
		h.takeIn(ctx, s, q)
		if n := q.trim(h.Now()); n > 0 {
			s.log("dropped %d unsent row(s): over %s old or over %d rows", n, MissedRowRetryWindow, maxQueuedRows)
		}
		fn(q)
		// Only now that the queue holds them, and names them in Taken: a run
		// that dies before this takes them in again, which counts twice rather
		// than not at all, and one that dies after it does not.
		return func(q *queue) bool { return h.forget(s, q) }
	})
}

// forget removes the files the queue has taken in and drops their names, and
// the names of files that are gone. It reports whether it dropped any. A file
// that cannot be removed keeps its name, and is not taken in again.
func (h *Hook) forget(s store, q *queue) bool {
	kept := q.Taken[:0:0]
	for _, name := range q.Taken {
		if !ownFile(name) {
			continue // a name from a damaged or planted queue is never removed
		}
		if err := removeFile(s.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			s.log("%s could not be removed (%v); its rows are not sent again", name, cause(err))
			kept = append(kept, name)
		}
	}
	changed := len(kept) != len(q.Taken)
	q.Taken = kept
	return changed
}

// takeIn adds to q what runs set aside while it was locked, oldest first, so
// that the oldest are what a bound drops: a drain removes the row it sent from
// the front. It also applies what a drain set aside, and deals with the
// temporary files a killed run left. A file is named in q.Taken from the moment
// its rows are in q.
func (h *Hook) takeIn(ctx context.Context, s store, q *queue) {
	taken := map[string]bool{}
	for _, name := range q.Taken {
		taken[name] = true
	}
	// A temporary file is of a run that was killed: what it set aside is taken
	// in, and what it saved of the queue or the cache is superseded.
	names := s.aside()
	var markers int // how many of names are markers, which go first
	for markers < len(names) && strings.HasPrefix(names[markers], sentPrefix) {
		markers++
	}
	for _, name := range s.stale() {
		if strings.HasPrefix(name, sentPrefix) {
			names = slices.Insert(names, markers, name)
			markers++
		} else if strings.HasPrefix(name, asidePrefix) {
			names = append(names, name)
		} else if err := removeFile(s.path(name)); err != nil {
			s.log("%s was left by a killed run and could not be removed (%v)", name, cause(err))
		} else {
			s.log("removed a file a run was killed while writing")
		}
	}
	added, files, looked := false, 0, 0
	for _, name := range names {
		if taken[name] {
			continue
		}
		// Files read whole count to maxAside; those that cannot be read count
		// to a larger bound, so that they cannot make a run's work unbounded.
		if files >= maxAside || looked >= maxLooked || ctx.Err() != nil {
			break // the next run takes in the rest; markers come first
		}
		looked++
		var a queue
		if err := s.read(name, &a); err != nil {
			var pe *fs.PathError
			if errors.As(err, &pe) {
				continue // an unreadable file does not use up the cap
			}
			files++
			s.log("a file of set-aside rows was damaged and was discarded")
			q.Taken = append(q.Taken, name)
			continue
		}
		files++
		q.Taken = append(q.Taken, name)
		if !h.owns(&a) {
			s.log("dropped %d unsent row(s) of another App, worker or server", len(a.Rows))
			continue
		}
		if len(a.Done) > 0 {
			q.Rows = slices.DeleteFunc(q.Rows, func(w waiting) bool { return slices.Contains(a.Done, w.ID) })
		}
		if a.GapSent {
			q.Sending = gap{}
		}
		for _, w := range a.Rows {
			q.NextID++
			w.ID = q.NextID
			q.Rows = append(q.Rows, w)
			added = true
		}
		q.Gap.merge(a.Gap)
	}
	if added {
		slices.SortStableFunc(q.Rows, func(x, y waiting) int { return x.At.Compare(y.At) })
	}
}

// waits reports whether the queue is inside its backoff. A time further off
// than any wait the server or this package sets means the clock went back.
func (q *queue) waits(now time.Time) bool {
	wait := q.RetryAt.Sub(now)
	return wait > 0 && wait <= 24*time.Hour
}

// failed notes a failed post and when to try next: never sooner than a parallel
// call was told to wait.
func (q *queue) failed(r *Refusal, now time.Time) {
	wait := min(firstBackoff<<min(q.Failures, 10), maxBackoff)
	if r.After > 0 {
		wait = min(r.After, 24*time.Hour)
	}
	q.Failures++
	if next := now.Add(wait); !q.waits(now) || next.After(q.RetryAt) {
		q.RetryAt = next
	}
}

// save is queue for what already happened, so it does not end with the run's
// budget. Nothing more is sent once that is over, so a run saves late only once.
func (h *Hook) save(ctx context.Context, s store, fn func(*queue)) error {
	return h.queue(context.WithoutCancel(ctx), s, fn)
}

// post sends the rows of one call, and queues those it could not send. It
// reports false when the queue stayed locked and they were set aside.
func (h *Hook) post(ctx context.Context, s store, rows []Row) bool {
	type miss struct {
		at    time.Time
		row   Row
		retry bool
	}
	var missed []miss
	var down *Refusal // the failure after which this run sends no more rows
	var q queue
	waits := s.read(queueFile, &q) == nil && h.owns(&q) && q.waits(h.Now())
	for _, row := range rows {
		m := miss{at: h.Now(), row: row, retry: true}
		if !waits && down == nil {
			rctx, cancel := context.WithTimeout(ctx, requestTimeout)
			err := h.Access(rctx, row)
			cancel()
			if err == nil {
				continue
			}
			if r := refusal(err); r.Retry {
				down = r
				s.log("an access row was not posted (%s); it is queued", r.Code)
			} else {
				m.retry = false
				s.log("an access row was refused (%s); it is not retried", r.Code)
			}
		}
		missed = append(missed, m)
	}
	if len(missed) == 0 {
		return true
	}
	add := func(q *queue) {
		for _, m := range missed {
			q.Gap.add(m.at)
			if m.retry {
				q.NextID++
				q.Rows = append(q.Rows, waiting{ID: q.NextID, At: m.at, Row: m.row})
			}
		}
	}
	err := h.save(ctx, s, func(q *queue) {
		add(q)
		if n := q.trim(h.Now()); n > 0 {
			s.log("dropped %d unsent row(s): over %s old or over %d rows", n, MissedRowRetryWindow, maxQueuedRows)
		}
		if down != nil {
			q.failed(down, h.Now())
		}
	})
	if errors.Is(err, errLocked) {
		a := queue{Server: h.Server, AppID: h.AppID, WorkerID: h.WorkerID}
		add(&a)
		if err = s.setAside(a); err == nil {
			s.log("%d access row(s) were set aside: the queue was locked", len(missed))
			return false
		}
	}
	if err != nil {
		s.log("%d access row(s) were lost: the queue could not be saved", len(missed))
	}
	return true
}

// drain sends what waits, oldest first, and then the gap row. One process does
// it at a time, so no row is sent twice.
func (h *Hook) drain(ctx context.Context, s store) {
	var q queue
	if s.read(queueFile, &q) == nil && q.empty() && len(s.aside()) == 0 && len(s.stale()) == 0 {
		return
	}
	lk := flock.New(s.path(drainFile), flock.SetPermissions(0o600))
	if ok, err := lk.TryLock(); err != nil || !ok {
		return
	}
	defer func() { _ = lk.Unlock() }()
	for range maxDrain {
		if h.queue(ctx, s, func(now *queue) {
			if len(now.Rows) == 0 {
				// Accesses missed while this gap row is sent count for the next.
				// One that did not arrive is still in Sending and goes again.
				now.Sending.merge(now.Gap)
				now.Gap = gap{}
			}
			q = *now
		}) != nil || ctx.Err() != nil || q.waits(h.Now()) {
			return
		}
		var send func(context.Context) error
		var sent func(*queue)
		var rowID int // what is sent, for the marker
		var rowSent, gapSent bool
		what := "a queued access row"
		switch {
		case len(q.Rows) > 0:
			next := q.Rows[0]
			rowID, rowSent = next.ID, true
			send = func(ctx context.Context) error { return h.Access(ctx, next.Row) }
			sent = func(q *queue) {
				// By id: a take-in may have put older rows before it.
				q.Rows = slices.DeleteFunc(q.Rows, func(w waiting) bool { return w.ID == next.ID })
			}
		case q.Sending.Count > 0:
			g := q.Sending
			what, gapSent = "the gap row", true
			send = func(ctx context.Context) error {
				return h.Gap(ctx, Gap{SessionID: h.SessionID, Harness: h.Harness, Count: g.Count, First: g.First, Last: g.Last})
			}
			sent = func(q *queue) { q.Sending = gap{} }
		default:
			return
		}
		rctx, cancel := context.WithTimeout(ctx, requestTimeout)
		err := send(rctx)
		cancel()
		if err != nil {
			r := refusal(err)
			if r.Retry {
				_ = h.save(ctx, s, func(q *queue) { q.failed(r, h.Now()) })
				return
			}
			s.log("%s was refused (%s) and dropped", what, r.Code)
		}
		if h.save(ctx, s, func(now *queue) {
			sent(now)
			if now.RetryAt.Equal(q.RetryAt) { // else a parallel call failed meanwhile
				now.Failures, now.RetryAt = 0, time.Time{}
			}
		}) != nil {
			// It was sent, and the queue cannot say so now: the next run that
			// holds the lock does, so that it is not sent again.
			mark := queue{Server: h.Server, AppID: h.AppID, WorkerID: h.WorkerID, GapSent: gapSent}
			if rowSent {
				mark.Done = []int{rowID}
			}
			if err := s.setAsideAs(sentPrefix, mark); err != nil {
				s.log("%s was sent and could not be marked as sent; it may be sent again", what)
			}
			return
		}
	}
}
