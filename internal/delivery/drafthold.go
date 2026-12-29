package delivery

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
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

// draftPruneEvery is how often Observe prunes the store (the first Observe
// always does); draftStaleAfter is how old an episode's last hold, or a leftover
// temp file, must be before it is dropped. An episode older than NoScreenGap is
// already closed to readers, so a day is far past any live one.
const (
	draftPruneEvery = time.Hour
	draftStaleAfter = 24 * time.Hour
	draftTempAge    = 10 * time.Minute
)

// draftTempName is the name os.CreateTemp gives the temp file of write and of
// MarkUnsupported: the file's name, a dot and digits. Prune removes only files of exactly this shape.
var draftTempName = regexp.MustCompile(`^(` + regexp.QuoteMeta(draftHoldsFile) + `|` + regexp.QuoteMeta(draftUnsupportedFile) + `)\.[0-9]+$`)

type draftEpisode struct {
	Since    time.Time `json:"since"`
	LastHeld time.Time `json:"lastHeld"`
	// Worker is the worker's name as delivery knows it (a name, never text from
	// a screen or a draft); absent in a file written before cli#4619.
	Worker string `json:"worker,omitempty"`
}

// DraftHolds is the store. Dir is the delivery state directory. The zero value
// with a Dir is ready; a reader and a writer are separate values (separate
// processes), and the file is the only thing they share.
type DraftHolds struct {
	Dir string
	// OnWriteError, when set, is called once when the store cannot be written
	// and again only after a write has succeeded in between (a store that stays
	// unwritable is one event, not one per delivery cycle). The error names the
	// path and the cause, never an episode's content.
	OnWriteError func(error)
	// Registered, when set, says whether a worker name is still registered on
	// this host; an episode of a worker that is not is pruned.
	Registered func(worker string) bool

	mu         sync.Mutex
	loaded     bool
	eps        map[string]draftEpisode
	failing    bool
	lastPruned time.Time
}

// Observe feeds one delivery event: a draft hold opens or extends the worker's
// episode (a gap longer than NoScreenGap starts a new one), and any event that
// shows the screen was read again (a delivery, a reconcile, a deferral, a hold
// of another reason) ends it. A write failure never stops a delivery: the store
// informs the roster. It is reported once through OnWriteError.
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
	d.pruneLocked(e.Time)
	if e.Kind == Held && e.Reason == HoldDraft {
		cur, ok := d.eps[e.WorkerID]
		switch {
		case !ok || e.Time.Sub(cur.LastHeld) > NoScreenGap:
			d.eps[e.WorkerID] = draftEpisode{Since: e.Time, LastHeld: e.Time, Worker: e.Worker}
		case e.Time.Sub(cur.LastHeld) >= draftTouch:
			cur.LastHeld = e.Time
			cur.Worker = e.Worker
			d.eps[e.WorkerID] = cur
		default:
			return
		}
		d.save()
		return
	}
	if endsHold(e, func(r string) bool { return r == HoldDraft }) {
		if _, ok := d.eps[e.WorkerID]; ok {
			delete(d.eps, e.WorkerID)
			d.save()
		}
	}
}

// save writes the store and reports a failure once per run of failures.
func (d *DraftHolds) save() {
	err := d.write()
	switch {
	case err == nil:
		d.failing = false
	case !d.failing:
		d.failing = true
		if d.OnWriteError != nil {
			d.OnWriteError(err)
		}
	}
}

// pruneLocked drops the episodes of workers that are no longer registered and
// those whose last hold is over a day old, and removes leftover temp files of
// write (an interrupted write can leave one). It runs at the first Observe and
// then at most hourly. Only a file named exactly like write's temp file and
// idle for draftTempAge goes: nothing else in the directory is touched. (The
// directory is the CLI's own state directory; a person's file named exactly
// like a temp file would go too.)
func (d *DraftHolds) pruneLocked(now time.Time) {
	if !d.lastPruned.IsZero() && now.Sub(d.lastPruned) < draftPruneEvery {
		return
	}
	d.lastPruned = now
	changed := false
	for id, ep := range d.eps {
		gone := ep.Worker != "" && d.Registered != nil && !d.Registered(ep.Worker)
		if gone || now.Sub(ep.LastHeld) > draftStaleAfter {
			delete(d.eps, id)
			changed = true
		}
	}
	if changed {
		d.save()
	}
	entries, err := os.ReadDir(d.Dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !ent.Type().IsRegular() || !draftTempName.MatchString(ent.Name()) {
			continue
		}
		if info, err := ent.Info(); err == nil && now.Sub(info.ModTime()) > draftTempAge {
			_ = os.Remove(filepath.Join(d.Dir, ent.Name()))
		}
	}
}

// DraftView is one read of the store at one time: the sweep takes one per run
// and asks it for every row, so the files are read once, not once per row.
type DraftView struct {
	eps         map[string]draftEpisode
	unsupported bool
	now         time.Time
}

// Snapshot reads the episode file and the refusal memo once. A missing or
// unreadable file is an empty view: nothing is open, so the sweep reports what
// the classifier says.
func (d *DraftHolds) Snapshot(now time.Time) *DraftView {
	v := &DraftView{eps: map[string]draftEpisode{}, now: now}
	if d.Dir == "" {
		return v
	}
	if eps, err := d.read(); err == nil {
		v.eps = eps
	}
	v.unsupported = d.Unsupported(now)
	return v
}

// Open reports whether the worker's delivery has held a draft for NoScreenAfter
// or more and the last such hold is no older than NoScreenGap at the view's time.
func (v *DraftView) Open(workerID string) bool {
	if v == nil || workerID == "" {
		return false
	}
	ep, ok := v.eps[workerID]
	return ok && v.now.Sub(ep.LastHeld) <= NoScreenGap && v.now.Sub(ep.Since) >= NoScreenAfter
}

// Unsupported reports whether a server refusal was remembered at the view's time.
func (v *DraftView) Unsupported() bool { return v != nil && v.unsupported }

// Open is Snapshot(now).Open(workerID): it reads the file each time (the writer
// is another process), so a caller asking about many workers takes a Snapshot.
func (d *DraftHolds) Open(workerID string, now time.Time) bool {
	return d.Snapshot(now).Open(workerID)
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

// draftUnsupportedFile remembers that the server refused draft_held (cli#3782:
// a server without hadron-server#6402). Delivery and the sweep both read it and
// send nothing until it expires, so an old server sees one refused attempt per
// DraftUnsupportedFor, not one per retry and per sweep.
const draftUnsupportedFile = "draft-held-unsupported"

// DraftUnsupportedFor is how long a refusal is remembered: long enough that a
// held draft costs an old server about one request an hour, short enough that a
// deploy of the server change is picked up within the hour.
const DraftUnsupportedFor = time.Hour

// MarkUnsupported records a refusal at now, written to a temp file and renamed
// like the episode file, so a reader (another process) never sees half a time
// and an interrupted write leaves the old memo. A write failure is dropped: the
// cost is only another attempt.
func (d *DraftHolds) MarkUnsupported(now time.Time) {
	if d.Dir == "" {
		return
	}
	tmp, err := os.CreateTemp(d.Dir, draftUnsupportedFile+".*")
	if err != nil {
		return
	}
	_, werr := tmp.WriteString(now.UTC().Format(time.RFC3339Nano))
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), filepath.Join(d.Dir, draftUnsupportedFile)) != nil {
		_ = os.Remove(tmp.Name())
	}
}

// Unsupported reports whether a refusal was recorded within DraftUnsupportedFor
// of now. A missing, unreadable or unparseable memo is "not remembered".
func (d *DraftHolds) Unsupported(now time.Time) bool {
	if d.Dir == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(d.Dir, draftUnsupportedFile))
	if err != nil {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, string(raw))
	return err == nil && now.Sub(at) < DraftUnsupportedFor && now.Sub(at) >= -time.Minute
}
