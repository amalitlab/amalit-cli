package team

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// cli#4645 (follow-up of #4644): the sweep remembers each session's recorded transcript path, so if the file that path
// names moves or is deleted while the session is open, the read keeps failing and the session is never reported again
// until it ends. A failed read drops that session's cached path, so the next pass asks the server again.

// movedTranscript builds the situation: the recorded path first reads fine, then the file moves, and the server names the
// new path. reads[path] is the model, or an error for a path that no longer exists.
type movedTranscript struct {
	*fakeModelSweep
	gone  map[string]bool
	known map[string]string // model by path while it exists
}

func newMovedTranscript() *movedTranscript {
	m := &movedTranscript{
		fakeModelSweep: oneSession("v1"),
		gone:           map[string]bool{},
		known:          map[string]string{"/t/old/s1.jsonl": "claude-opus-5-5", "/t/new/s1.jsonl": "claude-sonnet-5-5"},
	}
	m.files = map[string]string{"s1": "/t/old/s1.jsonl"}
	return m
}

func (m *movedTranscript) deps() modelSweepDeps {
	d := m.fakeModelSweep.deps()
	d.read = func(rec string, _ []string) (string, error) {
		m.calls = append(m.calls, "read")
		if m.gone[rec] {
			return "", errors.New("transcript not found")
		}
		return m.known[rec], nil
	}
	return d
}

// The first pass reports the model and caches the path. The file moves: the next pass cannot read it, sends nothing and
// drops the path. The pass after asks the server again, reads the new path and reports the session. Red against a sweep
// that keeps the cached path: it would read the old path for ever and never ask.
func TestModelSweepDropsTheCachedPathWhenItsReadFails4645(t *testing.T) {
	m := newMovedTranscript()
	runModelSweep(context.Background(), m.deps())
	if m.lookups != 1 || len(m.reports) != 1 {
		t.Fatalf("first pass: lookups=%d reports=%d, want 1 and 1", m.lookups, len(m.reports))
	}

	m.gone["/t/old/s1.jsonl"] = true
	m.files["s1"] = "/t/new/s1.jsonl" // what the server names from now on
	runModelSweep(context.Background(), m.deps())
	if len(m.reports) != 1 {
		t.Fatalf("a failed read sends nothing: reports %+v", m.reports)
	}
	if m.store.path("s1") != "" {
		t.Fatalf("a failed read must drop the cached path, still %q", m.store.path("s1"))
	}
	if m.lookups != 1 {
		t.Fatalf("the failing pass itself makes no new lookup: %d", m.lookups)
	}

	runModelSweep(context.Background(), m.deps())
	if m.lookups != 2 {
		t.Fatalf("the next pass must ask the server for the path again: lookups=%d", m.lookups)
	}
	if len(m.reports) != 2 || m.reports[1].LlmModel != "claude-sonnet-5-5" {
		t.Fatalf("the file back at the new path is reported: %+v", m.reports)
	}
	if got := m.store.path("s1"); got != "/t/new/s1.jsonl" {
		t.Errorf("the new path is cached again: %q", got)
	}
}

// A transient read error must not loop the server: one lookup per pass per session at most, and no lookup inside the
// pass that failed. The path the server names keeps failing, so every pass asks once and reads once.
func TestModelSweepAFailingReadCostsOneLookupPerPass4645(t *testing.T) {
	f := oneSession("v1")
	f.readErr = errors.New("permission denied")
	d := f.deps()
	for pass := 1; pass <= 3; pass++ {
		before := f.lookups
		runModelSweep(context.Background(), d)
		if got := f.lookups - before; got != 1 {
			t.Fatalf("pass %d made %d lookups, want exactly 1", pass, got)
		}
	}
	if len(f.reports) != 0 {
		t.Errorf("a file that cannot be read reports nothing: %+v", f.reports)
	}
}

// Only a failed read drops the path: a file that reads fine but names no model, or an unchanged model, keeps it.
func TestModelSweepKeepsTheCachedPathWhenTheReadSucceeds4645(t *testing.T) {
	f := oneSession("v1")
	f.models["/t/s1.jsonl"] = "" // read succeeds, no model yet
	runModelSweep(context.Background(), f.deps())
	runModelSweep(context.Background(), f.deps())
	if f.lookups != 1 || f.store.path("s1") != "/t/s1.jsonl" {
		t.Fatalf("an empty reading must keep the path: lookups=%d path=%q", f.lookups, f.store.path("s1"))
	}
	f.models["/t/s1.jsonl"] = "claude-opus-5-5"
	runModelSweep(context.Background(), f.deps())
	runModelSweep(context.Background(), f.deps()) // unchanged: nothing sent
	if f.lookups != 1 || len(f.reports) != 1 {
		t.Errorf("a readable file keeps its path and an unchanged model is sent once: lookups=%d reports=%d", f.lookups, len(f.reports))
	}
}

// The drop survives to the next pass (the sweep is a one-shot process): a restart must not bring the dead path back.
func TestModelSweepTheDroppedPathStaysDroppedAfterARestart4645(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session-models.json")
	f := oneSession("v1")
	f.store = loadReportedModels(file)
	runModelSweep(context.Background(), f.deps()) // caches the path, reports
	g := oneSession("v1")
	g.store = loadReportedModels(file)
	g.readErr = errors.New("gone")
	runModelSweep(context.Background(), g.deps()) // read fails: drop, saved
	h := oneSession("v1")
	h.store = loadReportedModels(file)
	h.clock = h.clock.Add(time.Minute)
	runModelSweep(context.Background(), h.deps())
	if h.lookups != 1 {
		t.Fatalf("after a restart the dropped path is asked for again: lookups=%d", h.lookups)
	}
}
