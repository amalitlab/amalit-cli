// Package piihook is the pre-tool hook of a worker's session that records its
// access to personal data (hadron-cli#3792, hadron-server#6321). Before a tool
// call runs, it checks the call against the App's list and posts one row per
// listed path or tool. It records; it never decides about the call, so nothing
// here can fail or delay it past a fixed bound, and it never holds content.
package piihook

import (
	"context"
	"errors"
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
	// budget bounds all of one run's requests, requestTimeout each of them. The
	// installed hook's own timeout is longer (hostpoller.piiHookTimeout).
	budget         = 5 * time.Second
	requestTimeout = 3 * time.Second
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
	AppID, WorkerID, SessionID string
	Harness                    string
	Now                        func() time.Time
	List                       func(ctx context.Context) (List, error)
	Access                     func(ctx context.Context, r Row) error
	Gap                        func(ctx context.Context, g Gap) error
}

// Notice logs text in dir once per session.
func Notice(dir, session, key, text string) {
	store{dir: dir, now: time.Now}.notice(session, key, text)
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
		s.notice(h.SessionID, "no-list", "this App has no personal-data access list; nothing is recorded")
	default:
		paths, record := list.paths(c, func(p string) string { return PathOf(h.Root, c.Cwd, p) })
		if record && len(paths) == 0 {
			paths = []string{""}
		}
		for _, p := range paths {
			h.post(ctx, s, Row{SessionID: h.SessionID, Harness: h.Harness, Tool: c.Tool, Path: p, Revision: list.Revision})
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
	if c.AppID == h.AppID {
		last = c.List
	}
	age := now.Sub(c.FetchedAt)
	if last != nil && c.SessionID == h.SessionID && age >= 0 && age < ListPoll {
		return last
	}
	if wait := c.RetryAt.Sub(now); c.AppID == h.AppID && wait > 0 && wait <= listRetry {
		return last
	}
	rctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	got, err := h.List(rctx)
	if err != nil {
		s.changeCache(func(c *cache) {
			if c.AppID != h.AppID {
				*c = cache{AppID: h.AppID, Notices: c.Notices}
			}
			c.RetryAt = now.Add(listRetry)
		})
		text := "the access list could not be read (" + refusal(err).Code + "); "
		if last == nil {
			text += "tool calls are not checked until it can be"
		} else {
			text += "the last one read still applies"
		}
		s.notice(h.SessionID, "list-unavailable", text)
		return last
	}
	s.changeCache(func(c *cache) {
		c.AppID, c.SessionID, c.List, c.FetchedAt, c.RetryAt = h.AppID, h.SessionID, &got, now, time.Time{}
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

// queue changes the queue of this App and worker. One another App or worker
// left in the same worktree is dropped: its rows are not this session's to send.
func (h *Hook) queue(s store, fn func(*queue)) error {
	return s.changeQueue(func(q *queue) {
		if (q.AppID != h.AppID || q.WorkerID != h.WorkerID) && !q.empty() {
			s.log("dropped %d unsent row(s) of another App or worker", len(q.Rows))
			*q = queue{}
		}
		q.AppID, q.WorkerID = h.AppID, h.WorkerID
		if n := q.trim(h.Now()); n > 0 {
			s.log("dropped %d unsent row(s): over %s old or over %d rows", n, MissedRowRetryWindow, maxQueuedRows)
		}
		fn(q)
	})
}

// waits reports whether the queue is inside its backoff. A time further off
// than any wait the server or this package sets means the clock went back.
func (q *queue) waits(now time.Time) bool {
	wait := q.RetryAt.Sub(now)
	return wait > 0 && wait <= 24*time.Hour
}

// failed notes a failed post and when to try next.
func (q *queue) failed(r *Refusal, now time.Time) {
	wait := min(firstBackoff<<min(q.Failures, 10), maxBackoff)
	if r.After > 0 {
		wait = min(r.After, 24*time.Hour)
	}
	q.Failures++
	q.RetryAt = now.Add(wait)
}

// post sends one new row, or queues it.
func (h *Hook) post(ctx context.Context, s store, row Row) {
	at := h.Now()
	var q queue
	var refused *Refusal
	if s.read(queueFile, &q) != nil || q.AppID != h.AppID || q.WorkerID != h.WorkerID || !q.waits(at) {
		rctx, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()
		err := h.Access(rctx, row)
		if err == nil {
			return
		}
		refused = refusal(err)
		if refused.Retry {
			s.log("an access row was not posted (%s); it is queued", refused.Code)
		} else {
			s.log("an access row was refused (%s); it is not retried", refused.Code)
		}
	}
	err := h.queue(s, func(q *queue) {
		q.Gap.add(at)
		if refused != nil && !refused.Retry {
			return
		}
		q.NextID++
		q.Rows = append(q.Rows, waiting{ID: q.NextID, At: at, Row: row})
		if n := q.trim(at); n > 0 {
			s.log("dropped %d unsent row(s): over %s old or over %d rows", n, MissedRowRetryWindow, maxQueuedRows)
		}
		if refused != nil {
			q.failed(refused, at)
		}
	})
	if err != nil {
		s.log("an access row was lost: the queue could not be written")
	}
}

// drain sends what waits, oldest first, and then the gap row. One process does
// it at a time, so no row is sent twice.
func (h *Hook) drain(ctx context.Context, s store) {
	var q queue
	if s.read(queueFile, &q) == nil && q.empty() {
		return
	}
	lk := flock.New(s.path(drainFile), flock.SetPermissions(0o600))
	if ok, err := lk.TryLock(); err != nil || !ok {
		return
	}
	defer func() { _ = lk.Unlock() }()
	for range maxDrain {
		if h.queue(s, func(now *queue) {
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
		what := "a queued access row"
		switch {
		case len(q.Rows) > 0:
			next := q.Rows[0]
			send = func(ctx context.Context) error { return h.Access(ctx, next.Row) }
			sent = func(q *queue) {
				if len(q.Rows) > 0 && q.Rows[0].ID == next.ID {
					q.Rows = q.Rows[1:]
				}
			}
		case q.Sending.Count > 0:
			g := q.Sending
			what = "the gap row"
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
				_ = h.queue(s, func(q *queue) { q.failed(r, h.Now()) })
				return
			}
			s.log("%s was refused (%s) and dropped", what, r.Code)
		}
		if h.queue(s, func(q *queue) { sent(q); q.Failures, q.RetryAt = 0, time.Time{} }) != nil {
			return
		}
	}
}
