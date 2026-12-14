package delivery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
	// Erasing says the deliverer set out to erase the line: its backspaces may
	// or may not have gone, so an empty composer no longer proves it arrived
	// (cli#3806).
	Erasing bool `json:"erasing,omitempty"`
}

func erasing(t unprovenTyping) bool { return t.Erasing }

// settleable is what an empty composer proves typed: not a line the deliverer
// set out to erase.
func settleable(typings []unprovenTyping) []unprovenTyping {
	return slices.DeleteFunc(slices.Clone(typings), erasing)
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
// deliverer erases itself never arrived: it is marked before the backspaces go
// out, and a marked line is never settled by an empty composer, whether or not
// their receipt came back or this process lived to read it.
//
// Entries are never aged out: a stranded line may sit in a composer for hours.
// A line is settled or dropped before another goes in, and the same typing is
// held once, so the file stays small. Callers hold the worker's lock.
type Unproven struct {
	Dir string

	mu sync.Mutex
	// mem holds what could not be written: this process still will not type it
	// again.
	mem map[string][]unprovenTyping
	// void marks a dropped file that could not be removed: it is not read again
	// by this process.
	void map[string]bool
}

func (s *Unproven) path(workerID string) (string, error) {
	if err := checkWorkerID(workerID); err != nil {
		return "", err
	}
	return filepath.Join(s.Dir, workerID+".json"), nil
}

// list is the worker's unsettled typings. An error means the memory could not
// be read, never that it is empty: that includes a file that does not parse,
// which a person has to remove. It takes mu itself, so add and write call it
// without holding mu.
func (s *Unproven) list(workerID string) ([]unprovenTyping, error) {
	path, err := s.path(workerID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []unprovenTyping
	if !s.void[workerID] {
		data, err := os.ReadFile(path) // #nosec G304 — our own state directory
		switch {
		case err == nil:
			if err := json.Unmarshal(data, &out); err != nil {
				return nil, fmt.Errorf("unproven memory %s: %w", path, err)
			}
		case !errors.Is(err, fs.ErrNotExist):
			return nil, err
		}
	}
	return append(out, s.mem[workerID]...), nil
}

// add remembers t, once: an Enter-only send of the same line, which never
// reports a turn, adds nothing. It is kept in memory when it cannot be written.
func (s *Unproven) add(workerID string, t unprovenTyping) {
	if have, err := s.list(workerID); err == nil && holds(have, t) {
		return
	}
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
	if err := s.store(path, append(have, t)); err != nil {
		return err
	}
	// The file now holds everything list returned.
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.mem, workerID)
	delete(s.void, workerID)
	return nil
}

// store replaces the worker's file with typings, atomically.
func (s *Unproven) store(path string, typings []unprovenTyping) error {
	data, err := json.Marshal(typings)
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

// erasedMark remembers only that backspaces went out for a line. It carries
// nothing to settle.
var erasedMark = unprovenTyping{Erasing: true}

// markErasing marks every unsettled typing of the worker, before the deliverer
// sends the backspaces that erase the line. With none held it stores a bare
// mark, as the line may be one nothing remembers (cli#3825). An error means the
// mark is not stored, so they must not be sent, and nothing is marked. A file
// that does not parse is left as it is: nothing is ever settled from it, and
// keepMark or the drop after the clear removes it.
func (s *Unproven) markErasing(workerID string) error {
	path, err := s.path(workerID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case !s.void[workerID]:
		if err := s.markFile(path, len(s.mem[workerID]) == 0); err != nil {
			return err
		}
	case len(s.mem[workerID]) == 0:
		if err := s.store(path, []unprovenTyping{erasedMark}); err != nil {
			return err
		}
		delete(s.void, workerID)
	}
	for i := range s.mem[workerID] {
		s.mem[workerID][i].Erasing = true
	}
	return nil
}

// markFile marks what is stored at path, storing a bare mark where nothing is
// stored and bare says nothing else is held.
func (s *Unproven) markFile(path string, bare bool) error {
	data, err := os.ReadFile(path) // #nosec G304 — our own state directory
	var have []unprovenTyping
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case json.Unmarshal(data, &have) != nil:
		return nil
	}
	if len(have) == 0 {
		if !bare {
			return nil
		}
		have = []unprovenTyping{erasedMark}
	}
	for i := range have {
		have[i].Erasing = true
	}
	return s.store(path, have)
}

// keepMark keeps the mark readable while the erased line can still be shown: a
// file that does not parse is replaced by a bare one, or the composer, once
// empty, could never be typed into.
func (s *Unproven) keepMark(workerID string) error {
	if _, err := s.list(workerID); err == nil {
		return nil
	}
	err := s.drop(workerID)
	// add holds it in memory when it cannot be stored.
	s.add(workerID, erasedMark)
	return err
}

func holds(have []unprovenTyping, t unprovenTyping) bool {
	want, err := json.Marshal(t)
	return err == nil && slices.ContainsFunc(have, func(h unprovenTyping) bool {
		got, err := json.Marshal(h)
		return err == nil && bytes.Equal(got, want)
	})
}

func writeSync(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

// drop forgets every unsettled typing of the worker, whether or not the file
// can be removed: a line proven erased must not later be settled as typed, by
// this process or the next. A file that cannot be removed is emptied where it
// is. The error still says it is there.
func (s *Unproven) drop(workerID string) error {
	path, err := s.path(workerID)
	if err != nil {
		return err
	}
	err = os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		// Writing to the file needs no permission on its directory. If this
		// fails too, only this process is protected, by void.
		_ = os.WriteFile(path, []byte("[]"), 0o600)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.mem, workerID)
	if err == nil {
		delete(s.void, workerID)
		return nil
	}
	if s.void == nil {
		s.void = map[string]bool{}
	}
	s.void[workerID] = true
	return err
}

// settle records what each unsettled typing carried, exactly as a confirmed
// send would have, and forgets them. The caller has proven the composer empty.
// The ack follows from the records, by the ordinary reconcile paths. On an
// error before the drop they are kept, and settled again later. A wake record
// already acked is left so: a settle that runs late must not move it back.
func (d *Deliverer) settle(workerID string, typings []unprovenTyping, at time.Time) error {
	recs, err := d.WakeRecords.List(workerID)
	if err != nil {
		return err
	}
	for _, t := range typings {
		if len(t.Ranges) > 0 {
			if err := d.Records.Put(Batch{WorkerID: workerID, BatchKey: t.BatchKey, Ranges: slices.Clone(t.Ranges)}, at); err != nil {
				return err
			}
		}
		for _, rec := range t.Reasons {
			if rec.Key == "" || recs[rec.Key].State == WakeAcked {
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
