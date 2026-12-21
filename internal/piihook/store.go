package piihook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

// The hook's files, beside the worktree's session binding. Every one is 0600.
const (
	cacheFile = "hadron-pii-access.json"
	queueFile = "hadron-pii-queue.json"
	logFile   = "hadron-pii-access.log"
	lockFile  = "hadron-pii-access.lock"
	drainFile = "hadron-pii-drain.lock"
	// asidePattern names what a run could not put in the queue because it was
	// locked: one file per run, so that writing it needs no lock.
	asidePattern = "hadron-pii-missed-*"
	// maxLog starts the log again once it is this long.
	maxLog = 256 << 10
)

// cache is the list last read, and the notices already given.
type cache struct {
	Server    string            `json:"server"`
	AppID     string            `json:"appId"`
	SessionID string            `json:"sessionId"`
	List      *List             `json:"list"`
	FetchedAt time.Time         `json:"fetchedAt"`
	RetryAt   time.Time         `json:"retryAt"`
	Notices   map[string]string `json:"notices"` // notice -> the session it was given in
}

// queue is what could not be posted. At is when the access was recorded here;
// it bounds the retry and is never sent.
type queue struct {
	Server   string    `json:"server"`
	AppID    string    `json:"appId"`
	WorkerID string    `json:"workerId"`
	NextID   int       `json:"nextId"`
	Rows     []waiting `json:"rows"`
	Gap      gap       `json:"gap"`
	Sending  gap       `json:"sending"` // the gap row being sent, kept until it arrives
	Failures int       `json:"failures"`
	RetryAt  time.Time `json:"retryAt"`
}

type waiting struct {
	ID  int       `json:"id"`
	At  time.Time `json:"at"`
	Row Row       `json:"row"`
}

// gap counts every access that was not posted when it happened, whether its
// row was delivered late or never.
type gap struct {
	Count int       `json:"count"`
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
}

func (g *gap) add(at time.Time) {
	if g.Count == 0 || at.Before(g.First) {
		g.First = at
	}
	if g.Count == 0 || at.After(g.Last) {
		g.Last = at
	}
	g.Count = min(g.Count+1, maxGapCount)
}

// merge adds the accesses o counts.
func (g *gap) merge(o gap) {
	if o.Count == 0 {
		return
	}
	n := g.Count
	g.add(o.First)
	g.add(o.Last)
	g.Count = min(n+o.Count, maxGapCount)
}

func (q *queue) empty() bool {
	return len(q.Rows) == 0 && q.Gap.Count == 0 && q.Sending.Count == 0
}

type store struct {
	dir string
	now func() time.Time
}

func (s store) path(name string) string { return filepath.Join(s.dir, name) }

// errLocked says another process kept the files for as long as a run waits.
var errLocked = errors.New("the hook's files are locked")

// locked runs fn while this process alone changes the files: a harness runs the
// hooks of parallel tool calls at the same time. It waits for the others until
// ctx ends, at most lockWait.
func (s store) locked(ctx context.Context, fn func() error) error {
	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	lk := flock.New(s.path(lockFile), flock.SetPermissions(0o600))
	ok, err := lk.TryLockContext(ctx, 5*time.Millisecond)
	if err != nil || !ok {
		return errLocked
	}
	defer func() { _ = lk.Unlock() }()
	return fn()
}

// read decodes a file into v. A missing file leaves v as it is; a damaged one
// is an error.
func (s store) read(name string, v any) error {
	b, err := os.ReadFile(s.path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// write replaces a file whole, so a reader never sees half of it.
func (s store) write(name string, v any) error {
	tmp, err := s.temp(name+".*.tmp", v)
	if err != nil {
		return err
	}
	return rename(tmp, s.path(name))
}

// temp writes v to a new file of the pattern and returns its path.
func (s store) temp(pattern string, v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(s.dir, pattern) // created 0600
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// rename moves tmp to name, or removes it when it cannot.
func rename(tmp, name string) error {
	err := os.Rename(tmp, name)
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// setAside keeps a queue's additions in a file of their own, which the next run
// that holds the lock takes in. The file has its name only once it is whole.
func (s store) setAside(q queue) error {
	tmp, err := s.temp(asidePattern+".tmp", q)
	if err != nil {
		return err
	}
	return rename(tmp, strings.TrimSuffix(tmp, ".tmp")+".json")
}

// aside lists what was set aside and not yet taken in.
func (s store) aside() (names []string) {
	entries, _ := os.ReadDir(s.dir)
	for _, e := range entries {
		if ok, _ := filepath.Match(asidePattern+".json", e.Name()); ok {
			names = append(names, e.Name())
		}
	}
	return names
}

func (s store) readCache() (c cache) {
	if s.read(cacheFile, &c) != nil {
		c = cache{}
	}
	return c
}

func (s store) changeCache(ctx context.Context, fn func(*cache)) {
	_ = s.locked(ctx, func() error {
		c := s.readCache()
		fn(&c)
		return s.write(cacheFile, c)
	})
}

// changeQueue runs fn on the queue and saves it, or removes the file once
// nothing is left in it. What fn returns runs once that is done, still locked.
func (s store) changeQueue(ctx context.Context, fn func(*queue) (saved func())) error {
	return s.locked(ctx, func() error {
		var q queue
		if err := s.read(queueFile, &q); err != nil {
			var io *fs.PathError
			if errors.As(err, &io) {
				return err // it may be readable the next time
			}
			q = queue{}
			s.log("the queue file was damaged and was discarded")
		}
		saved := fn(&q)
		if q.empty() {
			if err := os.Remove(s.path(queueFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		} else if err := s.write(queueFile, q); err != nil {
			return err
		}
		saved()
		return nil
	})
}

// trim drops what is past the retry window or over the size bound, oldest
// first, and returns how many.
func (q *queue) trim(now time.Time) int {
	before := len(q.Rows)
	q.Rows = slices.DeleteFunc(q.Rows, func(w waiting) bool { return now.Sub(w.At) > MissedRowRetryWindow })
	if over := len(q.Rows) - maxQueuedRows; over > 0 {
		q.Rows = slices.Delete(q.Rows, 0, over)
	}
	return before - len(q.Rows)
}

// log appends one line. No caller passes a path or text from the server.
func (s store) log(format string, args ...any) {
	name := s.path(logFile)
	mode := os.O_APPEND
	if fi, err := os.Stat(name); err == nil && fi.Size() > maxLog {
		mode = os.O_TRUNC
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|mode, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(s.now().UTC().Format(time.RFC3339) + " " + fmt.Sprintf(format, args...) + "\n")
	_ = f.Close()
}

// notice logs text once per session.
func (s store) notice(ctx context.Context, session, key, text string) {
	if s.dir == "" {
		return
	}
	s.changeCache(ctx, func(c *cache) {
		if given, ok := c.Notices[key]; ok && given == session {
			return
		}
		if c.Notices == nil {
			c.Notices = map[string]string{}
		}
		c.Notices[key] = session
		s.log("%s", text)
	})
}
