package delivery

// cli#3917: a writer killed between the temporary write and the rename leaves
// a file of screen text behind. It is removed, and only by someone who knows
// no writer is using it.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const leftover3917 = ".unrecognized-123456"

func seed3917(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNextWriteRemovesAnAbandonedTemporary3917(t *testing.T) {
	h := newHarness(t)
	abandoned := filepath.Join(filepath.Dir(rowFile3902(h)), leftover3917)
	seed3917(t, abandoned, "SECRET-ROW from a killed writer")
	h.show3902(odd3902(row3902))
	h.deliver(h.batch())
	rows3902(h)
	if _, err := os.Stat(abandoned); !os.IsNotExist(err) {
		t.Fatalf("the abandoned temporary is still there: %v", err)
	}
}

// A temporary a writer is between creating and renaming is not abandoned:
// neither a sweep nor a second writer removes it, and its write completes.
func TestARunningWritersTemporaryIsNeverRemoved3917(t *testing.T) {
	h := newHarness(t)
	other := &Unrecognized{Path: rowFile3902(h)}
	paused := 0
	h.d.Unrecognized.beforeRename = func() {
		paused++
		SweepUnrecognized(h.state)
		other.seen("w-ada", "Ada", "ada's row", h.now)
		if got := unrecognizedTemps(filepath.Dir(rowFile3902(h))); len(got) != 1 {
			t.Errorf("the running writer's temporary: %v, want the one", got)
		}
		if _, err := os.Stat(rowFile3902(h)); !os.IsNotExist(err) {
			t.Errorf("a second writer wrote under a held lock: %v", err)
		}
	}
	h.show3902(odd3902(row3902))
	h.deliver(h.batch())
	if paused != 1 {
		t.Fatalf("the writer paused %d times", paused)
	}
	if got := rows3902(h)[workerID].Row; got != row3902 {
		t.Fatalf("the paused write did not complete: %q", got)
	}
	// Ada's write was refused, and is tried again on the next pass.
	other.seen("w-ada", "Ada", "ada's row", h.now)
	if all := rows3902(h); all["w-ada"].Row != "ada's row" || len(all) != 2 {
		t.Fatalf("entries %+v", all)
	}
}

func TestSweepRemovesOnlyAbandonedTemporaries3917(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, "delivery")
	abandoned := filepath.Join(dir, leftover3917)
	keep := []string{
		filepath.Join(dir, UnrecognizedFile),
		filepath.Join(dir, ".status-1"),
		filepath.Join(dir, "records", leftover3917),
		filepath.Join(state, leftover3917),
		filepath.Join(dir, ".unrecognized-dir", "inside"),
	}
	for _, p := range append([]string{abandoned}, keep...) {
		seed3917(t, p, "x")
	}
	empty := filepath.Join(dir, ".unrecognized-empty") // a directory, not a temporary
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	keep = append(keep, empty)
	SweepUnrecognized(state)
	if _, err := os.Stat(abandoned); !os.IsNotExist(err) {
		t.Fatalf("still there: %v", err)
	}
	for _, p := range keep {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("removed: %v", err)
		}
	}
}

func TestSweepWithNothingAbandonedCreatesNothing3917(t *testing.T) {
	state := t.TempDir()
	SweepUnrecognized(state)
	if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
		t.Fatalf("%v %v", entries, err)
	}
	if err := os.Mkdir(filepath.Join(state, "delivery"), 0o700); err != nil {
		t.Fatal(err)
	}
	SweepUnrecognized(state)
	if entries, err := os.ReadDir(filepath.Join(state, "delivery")); err != nil || len(entries) != 0 {
		t.Fatalf("%v %v", entries, err)
	}
}

// The serialized outcome, events, hold reports and no-screen episode of a
// batch, a wake and a timing-unavailable wake carry no screen text.
func TestUnrecognizedRowIsInNoSerializedPayload3917(t *testing.T) {
	under := []string{"✻ Cogitated for 1m 3s", rule, "❯ ", rule, claudeHint, "  SECRET-ROW under the box"}
	wake := func(h *harness, busyDeadline time.Time) Outcome {
		h.wakeServer()
		return h.d.DeliverWake(context.Background(), Wake{WorkerID: workerID, Proof: "proof", Reasons: []WakeReason{tick("tk", tickAt)},
			DeliverAfter: h.now.Add(-time.Minute), BusyDeadline: busyDeadline}, h.r)
	}
	for name, c := range map[string]struct {
		screen []string
		run    func(*harness) Outcome
	}{
		"batch deferred busy":     {odd3902(row3902), func(h *harness) Outcome { return h.deliver(h.batch()) }},
		"batch screen-unknown":    {under, func(h *harness) Outcome { return h.deliver(h.batch()) }},
		"wake deferred busy":      {odd3902(row3902), func(h *harness) Outcome { return wake(h, h.now.Add(10*time.Minute)) }},
		"wake timing-unavailable": {odd3902(row3902), func(h *harness) Outcome { return wake(h, time.Time{}) }},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			var episodes []NoScreenEpisode
			tracker := &NoScreenTracker{Fire: func(ep NoScreenEpisode) error { episodes = append(episodes, ep); return nil }}
			h.d.Emit = func(e Event) { h.events = append(h.events, e); tracker.Observe(e) }
			h.show3902(c.screen)
			var outcomes []Outcome
			for range 5 {
				outcomes = append(outcomes, c.run(h))
				h.now = h.now.Add(NoScreenGap - time.Second)
				h.show3902(c.screen)
			}
			if rows3902(h)[workerID].Row == "" {
				t.Fatal("no row was kept, so this shows nothing")
			}
			if len(h.events) == 0 {
				t.Fatal("no event was emitted, so this shows nothing")
			}
			if name == "batch screen-unknown" && len(episodes) == 0 {
				t.Fatal("no no-screen episode fired")
			}
			for what, v := range map[string]any{"outcomes": outcomes, "events": h.events, "holds": h.server.holds, "episodes": episodes} {
				b, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(b), "SECRET-ROW") {
					t.Errorf("screen text in the %s: %s", what, b)
				}
			}
		})
	}
}
