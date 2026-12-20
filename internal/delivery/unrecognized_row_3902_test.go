package delivery

// cli#3902: the poller keeps the row it could not match when it holds a line on
// an unrecognized screen, in one owner-only file in the host's state, and
// nowhere else.

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type rowEntry3902 struct {
	Worker   string    `json:"worker"`
	WorkerID string    `json:"workerId"`
	Since    time.Time `json:"since"`
	Row      string    `json:"row"`
}

func rowFile3902(h *harness) string {
	return filepath.Join(h.state, "delivery", "unrecognized.json")
}

func rows3902(h *harness) map[string]rowEntry3902 {
	h.t.Helper()
	b, err := os.ReadFile(rowFile3902(h))
	if err != nil {
		h.t.Fatalf("no record of the unmatched row: %v", err)
	}
	var doc struct {
		Workers map[string]rowEntry3902 `json:"workers"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		h.t.Fatalf("record is not JSON: %v: %s", err, b)
	}
	return doc.Workers
}

// odd3902 is an empty Claude composer under a row nothing classifies: idle is
// not proven, so the line is deferred as busy and `orca terminal status` reads
// locked/unrecognized (the shape of cli#3899).
func odd3902(row string) []string {
	return []string{row, rule, "❯ ", rule, claudeHint}
}

const row3902 = "SECRET-ROW nobody classified"

func (h *harness) show3902(lines []string) {
	h.orca.screens["term_j"], h.orca.reads["term_j"] = nil, 0
	h.orca.screens["term_j"] = append(h.orca.screens["term_j"], screen(lines))
}

func TestUnrecognizedDeferralKeepsTheRow3902(t *testing.T) {
	h := newHarness(t)
	h.show3902(odd3902(row3902))
	began := h.now
	if o := h.deliver(h.batch()); o.Kind != Deferred || o.Reason != "busy" {
		t.Fatalf("outcome %+v", o)
	}
	e := rows3902(h)[workerID]
	if e.Worker != "Joshua" || e.WorkerID != workerID || !e.Since.Equal(began) || e.Row != row3902 {
		t.Fatalf("entry %+v", e)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(rowFile3902(h))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v %v, want 0600", info.Mode(), err)
		}
	}
	// Once per episode: a later pass of the same episode writes nothing, even
	// when the row on screen has changed, or the file has gone.
	h.now = h.now.Add(time.Minute)
	h.show3902(odd3902("another unclassified row"))
	h.deliver(h.batch())
	if got := rows3902(h)[workerID]; got != e {
		t.Fatalf("rewritten within the episode: %+v", got)
	}
	if err := os.Remove(rowFile3902(h)); err != nil {
		t.Fatal(err)
	}
	h.now = h.now.Add(time.Minute)
	h.deliver(h.batch())
	if _, err := os.Stat(rowFile3902(h)); !os.IsNotExist(err) {
		t.Fatalf("written again within one episode: %v", err)
	}
}

func TestUnrecognizedRowStaysAfterTheHoldEndsAndTheNextEpisodeReplacesIt3902(t *testing.T) {
	h := newHarness(t)
	other := rowEntry3902{Worker: "Ada", WorkerID: "w-ada", Since: h.now.Add(-time.Hour), Row: "ada's row"}
	seed, err := json.Marshal(map[string]any{"workers": map[string]rowEntry3902{"w-ada": other}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(rowFile3902(h)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rowFile3902(h), seed, 0o600); err != nil {
		t.Fatal(err)
	}
	h.show3902(odd3902(row3902))
	h.deliver(h.batch())
	h.show3902(claudeIdle)
	h.now = h.now.Add(time.Minute)
	if o := h.deliver(h.batch()); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
	if got := rows3902(h)[workerID].Row; got != row3902 {
		t.Fatalf("after the hold ended: %q", got)
	}
	h.now = h.now.Add(time.Minute)
	began := h.now
	h.show3902(odd3902("second episode row"))
	h.deliver(h.batch(6))
	all := rows3902(h)
	if e := all[workerID]; e.Row != "second episode row" || !e.Since.Equal(began) {
		t.Fatalf("second episode: %+v", e)
	}
	if all["w-ada"] != other || len(all) != 2 {
		t.Fatalf("another worker's entry changed: %+v", all)
	}
}

// A screen read as anything else ends the episode; so does a long silence.
func TestUnrecognizedEpisodeEnds3902(t *testing.T) {
	for name, between := range map[string]func(*harness){
		"busy screen": func(h *harness) {
			h.show3902(claudeBusy)
			h.now = h.now.Add(time.Minute)
			h.deliver(h.batch())
		},
		"draft": func(h *harness) {
			h.show3902(claudeTyped("a person is typing"))
			h.now = h.now.Add(time.Minute)
			h.deliver(h.batch())
		},
		"no pass for longer than the gap": func(h *harness) {
			h.now = h.now.Add(NoScreenGap + time.Second)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.show3902(odd3902(row3902))
			h.deliver(h.batch())
			between(h)
			h.show3902(odd3902("later row"))
			h.now = h.now.Add(time.Second)
			h.deliver(h.batch())
			if got := rows3902(h)[workerID].Row; got != "later row" {
				t.Fatalf("row %q, want the new episode's", got)
			}
		})
	}
}

func TestUnrecognizedScreenUnknownHoldAndWakeKeepTheRow3902(t *testing.T) {
	under := []string{"✻ Cogitated for 1m 3s", rule, "❯ ", rule, claudeHint, "  SECRET-ROW under the box"}
	t.Run("batch held screen-unknown", func(t *testing.T) {
		h := newHarness(t)
		h.show3902(under)
		h.wantHold(h.deliver(h.batch()), HoldScreenUnknown)
		if got := rows3902(h)[workerID].Row; got != "SECRET-ROW under the box" {
			t.Fatalf("row %q", got)
		}
	})
	t.Run("wake", func(t *testing.T) {
		h := newHarness(t)
		h.wakeServer()
		h.show3902(odd3902(row3902))
		o := h.d.DeliverWake(context.Background(), Wake{WorkerID: workerID, Proof: "proof", Reasons: []WakeReason{tick("tk", tickAt)},
			DeliverAfter: h.now.Add(-time.Minute), BusyDeadline: h.now.Add(10 * time.Minute)}, h.r)
		if o.Kind != Deferred || o.Reason != "busy" {
			t.Fatalf("outcome %+v", o)
		}
		if got := rows3902(h)[workerID].Row; got != row3902 {
			t.Fatalf("row %q", got)
		}
	})
}

// A running turn and a draft are not unrecognized holds: nothing is kept.
func TestNoRowForARecognizedHold3902(t *testing.T) {
	for name, lines := range map[string][]string{"busy": claudeBusy, "draft": claudeTyped("mine to send"), "idle": claudeIdle} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.show3902(lines)
			h.deliver(h.batch())
			if _, err := os.Stat(rowFile3902(h)); !os.IsNotExist(err) {
				t.Fatalf("a record exists: %v", err)
			}
		})
	}
}

func TestUnrecognizedRowIsClippedAt80Runes3902(t *testing.T) {
	h := newHarness(t)
	h.show3902(odd3902(strings.Repeat("é", 200)))
	h.deliver(h.batch())
	got := rows3902(h)[workerID].Row
	if utf8.RuneCountInString(got) != 81 || !strings.HasSuffix(got, "…") {
		t.Fatalf("%d runes: %q", utf8.RuneCountInString(got), got)
	}
}

// A write that fails changes nothing about the pass, and is tried again.
func TestUnrecognizedRowWriteFailureDoesNotChangeThePass3902(t *testing.T) {
	h := newHarness(t)
	if err := os.MkdirAll(rowFile3902(h), 0o700); err != nil {
		t.Fatal(err)
	}
	h.show3902(odd3902(row3902))
	if o := h.deliver(h.batch()); o.Kind != Deferred || o.Reason != "busy" {
		t.Fatalf("outcome %+v", o)
	}
	if err := os.Remove(rowFile3902(h)); err != nil {
		t.Fatal(err)
	}
	h.now = h.now.Add(time.Minute)
	h.deliver(h.batch())
	if got := rows3902(h)[workerID].Row; got != row3902 {
		t.Fatalf("not retried: %q", got)
	}
}

// The row reaches no event (the journal), no hold report and no other file.
func TestUnrecognizedRowAppearsNowhereElse3902(t *testing.T) {
	for name, lines := range map[string][]string{
		"busy":           odd3902(row3902),
		"screen-unknown": {"✻ Cogitated for 1m 3s", rule, "❯ ", rule, claudeHint, "  SECRET-ROW under the box"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.show3902(lines)
			o := h.deliver(h.batch())
			rows3902(h)
			if said := fmt.Sprintf("%+v %+v %+v", o, h.events, h.server.holds); strings.Contains(said, "SECRET-ROW") {
				t.Fatalf("screen text left the file: %s", said)
			}
			err := filepath.WalkDir(h.state, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || path == rowFile3902(h) {
					return err
				}
				b, err := os.ReadFile(path)
				if strings.Contains(string(b), "SECRET-ROW") {
					t.Errorf("screen text in %s", path)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Passes closer together than the gap are one episode, however long it runs.
func TestUnrecognizedEpisodeLongerThanTheGapIsOne3902(t *testing.T) {
	h := newHarness(t)
	began := h.now
	h.show3902(odd3902(row3902))
	h.deliver(h.batch())
	for range 4 {
		h.now = h.now.Add(NoScreenGap - time.Second)
		h.show3902(odd3902("later row"))
		h.deliver(h.batch())
	}
	if e := rows3902(h)[workerID]; e.Row != row3902 || !e.Since.Equal(began) {
		t.Fatalf("a long episode was split: %+v", e)
	}
}

// A pass that names no row records nothing, and keeps a running episode open.
func TestUnrecognizedPassWithoutARow3902(t *testing.T) {
	h := newHarness(t)
	u := h.d.Unrecognized
	u.seen(workerID, "Joshua", "", h.now)
	if _, err := os.Stat(rowFile3902(h)); !os.IsNotExist(err) {
		t.Fatalf("an entry with no row: %v", err)
	}
	u.seen(workerID, "Joshua", row3902, h.now)
	u.seen(workerID, "Joshua", "", h.now.Add(NoScreenGap-time.Second))
	u.seen(workerID, "Joshua", "later row", h.now.Add(2*NoScreenGap-2*time.Second))
	if got := rows3902(h)[workerID].Row; got != row3902 {
		t.Fatalf("row %q: the episode was not kept open", got)
	}
}

// A wake with no busy deadline on an unproven idle is held for want of it, and
// the screen it was held on is still the unmatched one.
func TestUnrecognizedTimingUnavailableHoldKeepsTheRow3902(t *testing.T) {
	h := newHarness(t)
	h.wakeServer()
	h.show3902(odd3902(row3902))
	o := h.d.DeliverWake(context.Background(), Wake{WorkerID: workerID, Proof: "proof", Reasons: []WakeReason{tick("tk", tickAt)},
		DeliverAfter: h.now.Add(-time.Minute)}, h.r)
	if o.Kind != Held || o.Reason != HoldTimingUnavailable {
		t.Fatalf("outcome %+v", o)
	}
	if got := rows3902(h)[workerID].Row; got != row3902 {
		t.Fatalf("row %q", got)
	}
}
