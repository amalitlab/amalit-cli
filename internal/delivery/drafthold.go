package delivery

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// cli#3782: the draft-hold episode, kept where both processes can read it.
// Delivery (`host run`) sees every hold; `team health sweep` is a separate
// process that rewrites the roster's report on its own schedule, and its newer
// report replaces the delivery's. So the sweep cannot rely on delivery's one
// report: it asks this store whether the worker's delivery has been held for a
// draft for NoScreenAfter, and says draft_held itself while that is so.
//
// It stores times and worker ids only: never screen text, a draft or a span.

// draftHoldsFile is the store's file in the delivery state directory.
const draftHoldsFile = "draft-holds.json"

// draftTouch is how often an unchanged episode's last-hold time is rewritten:
// the sweep reads freshness against NoScreenGap, so a minute is far inside it
// and a delivery cycle (about 30 seconds) does not write the file each time.
const draftTouch = time.Minute

type draftEpisode struct {
	Since    time.Time `json:"since"`
	LastHeld time.Time `json:"lastHeld"`
}

// DraftHolds is the store. Dir is the delivery state directory. The zero value
// with a Dir is ready; a reader and a writer are separate values (separate
// processes), and the file is the only thing they share.
type DraftHolds struct {
	Dir string

	mu     sync.Mutex
	loaded bool
	eps    map[string]draftEpisode
}

// Observe feeds one delivery event: a draft hold opens or extends the worker's
// episode (a gap longer than NoScreenGap starts a new one), and any event that
// shows the screen was read again (a delivery, a reconcile, a deferral, a hold
// of another reason) ends it. Write failures are dropped: the store informs the
// roster, it never stops a delivery.
func (d *DraftHolds) Observe(e Event) {
	if e.WorkerID == "" || d.Dir == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.loaded {
		d.eps, _ = d.read()
		d.loaded = true
	}
	if e.Kind == Held && e.Reason == HoldDraft {
		cur, ok := d.eps[e.WorkerID]
		switch {
		case !ok || e.Time.Sub(cur.LastHeld) > NoScreenGap:
			d.eps[e.WorkerID] = draftEpisode{Since: e.Time, LastHeld: e.Time}
		case e.Time.Sub(cur.LastHeld) >= draftTouch:
			cur.LastHeld = e.Time
			d.eps[e.WorkerID] = cur
		default:
			return
		}
		_ = d.write()
		return
	}
	if endsHold(e, func(r string) bool { return r == HoldDraft }) {
		if _, ok := d.eps[e.WorkerID]; ok {
			delete(d.eps, e.WorkerID)
			_ = d.write()
		}
	}
}

// Open reports whether the worker's delivery has held a draft for NoScreenAfter
// or more and the last such hold is no older than NoScreenGap at now. It reads
// the file each time (the writer is another process); a missing or unreadable
// file is "not open", so the sweep reports what the classifier says.
func (d *DraftHolds) Open(workerID string, now time.Time) bool {
	if workerID == "" || d.Dir == "" {
		return false
	}
	eps, err := d.read()
	if err != nil {
		return false
	}
	ep, ok := eps[workerID]
	return ok && now.Sub(ep.LastHeld) <= NoScreenGap && now.Sub(ep.Since) >= NoScreenAfter
}

func (d *DraftHolds) path() string { return filepath.Join(d.Dir, draftHoldsFile) }

func (d *DraftHolds) read() (map[string]draftEpisode, error) {
	eps := map[string]draftEpisode{}
	raw, err := os.ReadFile(d.path())
	if errors.Is(err, os.ErrNotExist) {
		return eps, nil
	}
	if err != nil {
		return eps, err
	}
	if err := json.Unmarshal(raw, &eps); err != nil || eps == nil {
		return map[string]draftEpisode{}, err
	}
	return eps, nil
}

// write replaces the file whole, so a concurrent reader sees the old or the new
// episodes, never half of either.
func (d *DraftHolds) write() error {
	raw, err := json.Marshal(d.eps)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(d.Dir, draftHoldsFile+".*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		if werr != nil {
			return werr
		}
		return cerr
	}
	if err := os.Rename(tmp.Name(), d.path()); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}
