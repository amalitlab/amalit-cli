package delivery

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// unprovenTyping is what one line carried when Orca accepted it and nothing
// proved the agent submitted it (cli#3789): a batch's messages, or a wake's
// reasons. It holds no text and no proof.
type unprovenTyping struct {
	BatchKey string       `json:"batchKey,omitempty"`
	Ranges   []Range      `json:"ranges,omitempty"`
	Reasons  []WakeRecord `json:"reasons,omitempty"`
}

// wakeTyping is the unprovenTyping of a line typed for reasons.
func wakeTyping(reasons []WakeReason) unprovenTyping {
	t := unprovenTyping{}
	for _, r := range reasons {
		rec := WakeRecord{Key: r.Key()}
		if r.Kind == WakeTick {
			rec.TickerID, rec.TickAt = r.TickerID, r.LastTickAt.UTC()
		}
		t.Reasons = append(t.Reasons, rec)
	}
	return t
}

// Unproven remembers, per worker, the lines typed without proof of submission,
// on disk so that a restarted poller does not type them again. It is not
// delivery evidence: nothing is acknowledged from it. Once the composer is
// proven empty the line has left it, and settle turns what it carried into
// records (cor:agt:080:12: an unproven typing counts as typed). A line the
// deliverer erases itself never arrived, and is dropped.
//
// Entries are never aged out: a stranded line may sit in a composer for hours.
// There is at most one line in a composer, and it is settled or dropped before
// another goes in, so the file stays small. Callers hold the worker's lock.
type Unproven struct {
	Dir string

	mu sync.Mutex
	// mem holds what could not be written: this process still will not type it
	// again.
	mem map[string][]unprovenTyping
}

func (s *Unproven) path(workerID string) (string, error) {
	if err := checkWorkerID(workerID); err != nil {
		return "", err
	}
	return filepath.Join(s.Dir, workerID+".json"), nil
}

// list is the worker's unsettled typings. An error means the memory could not
// be read, never that it is empty. A file that does not parse is ignored, as
// Records.List does.
func (s *Unproven) list(workerID string) ([]unprovenTyping, error) {
	path, err := s.path(workerID)
	if err != nil {
		return nil, err
	}
	var out []unprovenTyping
	data, err := os.ReadFile(path) // #nosec G304 — our own state directory
	switch {
	case err == nil:
		if json.Unmarshal(data, &out) != nil {
			out = nil
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append(out, s.mem[workerID]...), nil
}

// add remembers t. It is kept in memory when it cannot be written.
func (s *Unproven) add(workerID string, t unprovenTyping) {
	if s.write(workerID, t) == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mem == nil {
		s.mem = map[string][]unprovenTyping{}
	}
	s.mem[workerID] = append(s.mem[workerID], t)
}

func (s *Unproven) write(workerID string, t unprovenTyping) error {
	path, err := s.path(workerID)
	if err != nil {
		return err
	}
	have, err := s.list(workerID)
	if err != nil {
		return err
	}
	data, err := json.Marshal(append(have, t))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".unproven-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := errors.Join(tmp.Chmod(0o600), writeSync(tmp, data), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func writeSync(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

// drop forgets every unsettled typing of the worker.
func (s *Unproven) drop(workerID string) error {
	path, err := s.path(workerID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.mem, workerID)
	return nil
}

// settle records what each unsettled typing carried, exactly as a confirmed
// send would have, and forgets them. The caller has proven the composer empty.
// The ack follows from the records, by the ordinary reconcile paths. On an
// error they are kept, and settled again later.
func (d *Deliverer) settle(workerID string, typings []unprovenTyping, at time.Time) error {
	for _, t := range typings {
		if len(t.Ranges) > 0 {
			if err := d.Records.Put(Batch{WorkerID: workerID, BatchKey: t.BatchKey, Ranges: slices.Clone(t.Ranges)}, at); err != nil {
				return err
			}
		}
		for _, rec := range t.Reasons {
			if rec.Key == "" {
				continue
			}
			rec.State, rec.WorkerID, rec.At = WakeTyped, workerID, at.UTC()
			if err := d.WakeRecords.put(rec); err != nil {
				return err
			}
		}
	}
	return d.Unproven.drop(workerID)
}
