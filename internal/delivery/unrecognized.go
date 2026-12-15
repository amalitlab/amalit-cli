package delivery

// cli#3902: when a line is held on an unrecognized screen, the row that could
// not be matched is kept on this host, so the hold can be diagnosed after the
// screen has moved on. The row is screen text: it goes into this one owner-only
// file and nowhere else, never into an event, a report or a log.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
	ts "github.com/hadron-memory/hadron-cli/internal/terminalstatus"
)

// UnrecognizedFile is the record's name under <state>/delivery.
const UnrecognizedFile = "unrecognized.json"

// UnrecognizedEntry is one worker's last unrecognized episode. Row is screen
// text, clipped by orcaterm.UnmatchedLine.
type UnrecognizedEntry struct {
	Worker   string    `json:"worker"`
	WorkerID string    `json:"workerId"`
	Since    time.Time `json:"since"`
	Row      string    `json:"row"`
}

type unrecognizedDoc struct {
	Workers map[string]UnrecognizedEntry `json:"workers"`
}

// Unrecognized keeps the record: one entry per worker, written once per
// episode. An episode ends when a pass reads the worker's screen as anything
// else, or when no unrecognized pass arrives for NoScreenGap; the entry stays
// until the worker's next episode replaces it. Episodes are in memory: a
// restart inside one records it again. Safe for concurrent use.
type Unrecognized struct {
	Path string

	mu  sync.Mutex
	eps map[string]*unrecognizedEpisode
}

type unrecognizedEpisode struct {
	entry   UnrecognizedEntry
	last    time.Time
	written bool
}

// seen notes an unrecognized pass of a worker at now. An episode starts at the
// first one that names a row, and is written then; a write that fails is tried
// again on the next pass, and is never the pass's concern.
func (u *Unrecognized) seen(workerID, name, row string, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	ep := u.eps[workerID]
	if ep != nil && now.Sub(ep.last) > NoScreenGap {
		ep = nil
		delete(u.eps, workerID)
	}
	if ep == nil {
		if row == "" {
			return
		}
		ep = &unrecognizedEpisode{entry: UnrecognizedEntry{Worker: name, WorkerID: workerID, Since: now.UTC(), Row: row}}
		if u.eps == nil {
			u.eps = map[string]*unrecognizedEpisode{}
		}
		u.eps[workerID] = ep
	}
	ep.last = now
	if !ep.written {
		ep.written = u.write(ep.entry) == nil
	}
}

// end closes a worker's episode. The entry stays on disk.
func (u *Unrecognized) end(workerID string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.eps, workerID)
}

// write replaces one worker's entry by atomic rename, leaving the others. A
// file that cannot be read is left alone, so no other worker's entry is lost;
// one that does not parse is replaced.
func (u *Unrecognized) write(e UnrecognizedEntry) error {
	doc := unrecognizedDoc{}
	old, err := os.ReadFile(u.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case json.Unmarshal(old, &doc) != nil:
		doc = unrecognizedDoc{}
	}
	if doc.Workers == nil {
		doc.Workers = map[string]UnrecognizedEntry{}
	}
	doc.Workers[e.WorkerID] = e
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	dir := filepath.Dir(u.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".unrecognized-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), u.Path)
}

// noteScreen keeps the unmatched row of a pass that did not type because the
// screen could not be matched: a screen-unknown hold, a busy deferral of an
// idle that was not proven, or a hold for want of a busy deadline, on a screen
// `orca terminal status` reads as unrecognized. A typed line and any other hold
// or deferral end the episode. A pass that judged nothing (an error, a second
// read asked for) leaves it as it is.
func (d *Deliverer) noteScreen(r Recipient, t orcaterm.Terminal, sc *orcaterm.Screen, o Outcome, typed bool) {
	if d.Unrecognized == nil {
		return
	}
	unmatched := o.Kind == Held && (o.Reason == HoldScreenUnknown || o.Reason == HoldTimingUnavailable) ||
		o.Kind == Deferred && o.Reason == "busy"
	if !unmatched {
		if typed || o.Kind == Held || o.Kind == Deferred {
			d.Unrecognized.end(r.WorkerID)
		}
		return
	}
	now := d.Now()
	obs := orcaterm.Classify(t, sc, now)
	if obs.Reason != ts.Unrecognized {
		d.Unrecognized.end(r.WorkerID)
		return
	}
	d.Unrecognized.seen(r.WorkerID, r.Name, strings.TrimPrefix(obs.Detail, orcaterm.UnmatchedPrefix), now)
}
