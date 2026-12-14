package delivery

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// cli#3789: a line Orca accepted, with no proof the agent submitted it, counts
// as typed (cor:agt:080:12, cor:agt:100:05). Once the composer reads empty it
// is recorded and acknowledged, and never typed again.

var unprovenReceipt = orcaterm.Receipt{Accepted: true, Stages: []string{"input_accepted"}}

var foreignDraft = &orcaterm.Screen{Source: "screen", Tail: claudeIdle, Draft: "my half-written question"}

func holdsLine(text string) *orcaterm.Screen {
	return &orcaterm.Screen{Source: "screen", Tail: claudeIdle, Draft: text}
}

// show replaces what the terminal shows on the next reads.
func (h *harness) show(screens ...*orcaterm.Screen) {
	h.orca.screens["term_j"] = screens
	h.orca.reads["term_j"] = 0
}

// restart is a new poller process over the same state directory.
func (h *harness) restart() {
	old := h.d
	h.d = New(h.server, h.orca, h.state)
	h.d.Now, h.d.Bound, h.d.Emit = old.Now, old.Bound, old.Emit
	h.d.Wakes = old.Wakes
}

// unprovenBatch types b and leaves it in the composer: held not-submitted.
func (h *harness) unprovenBatch(b Batch) {
	h.t.Helper()
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), holdsLine(b.Text))
	h.wantHold(h.deliver(b), HoldNotSubmitted)
}

func (h *harness) unprovenWake(w Wake, line string) {
	h.t.Helper()
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), holdsLine(line))
	if o := h.deliverWake(w); o.Kind != Held || o.Reason != HoldNotSubmitted {
		h.t.Fatalf("outcome %+v, want held not-submitted", o)
	}
}

func (h *harness) wantSends(n int) {
	h.t.Helper()
	if len(h.orca.sends) != n {
		h.t.Fatalf("sends = %d, want %d: %+v", len(h.orca.sends), n, h.orca.sends)
	}
}

func TestAnUnprovenBatchIsNeverTypedAgainOnceTheComposerIsEmpty(t *testing.T) {
	for name, restart := range map[string]bool{"same process": false, "after a poller restart": true} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			b := h.batch()
			h.unprovenBatch(b)
			if restart {
				h.restart()
			}
			h.show(screen(claudeIdle))
			o := h.deliver(b)
			h.wantSends(1)
			if o.Kind != Reconciled {
				t.Fatalf("outcome %+v, want reconciled", o)
			}
			if a := h.ack(-1); a.through != nil || len(h.server.acks) != 1 {
				t.Fatalf("want one whole ack: %+v", h.server.acks)
			}
		})
	}
}

func TestAnUnprovenWakeIsNeverTypedAgainOnceTheComposerIsEmpty(t *testing.T) {
	for name, restart := range map[string]bool{"same process": false, "after a poller restart": true} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			w := h.wake(tick("tk1", tickAt))
			h.unprovenWake(w, tickLine)
			if restart {
				h.restart()
			}
			h.show(screen(claudeIdle))
			o := h.deliverWake(w)
			h.wantSends(1)
			if o.Kind != Reconciled || len(h.wakeServer().acks) != 1 {
				t.Fatalf("outcome %+v acks %v", o, h.wakeServer().acks)
			}
			h.wantWakeRecord(w.Reasons[0].Key(), WakeAcked)
		})
	}
}

// The m1 shape: Orca's draft of the stranded line read as foreign for a while,
// then the composer emptied.
func TestAnUnprovenLineReadAsAForeignDraftThenGoneIsNotTypedAgain(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.unprovenWake(w, tickLine)
	h.show(foreignDraft)
	for range 3 {
		if o := h.deliverWake(w); o.Kind != Held || o.Reason != HoldDraft {
			t.Fatalf("outcome %+v", o)
		}
	}
	h.wantSends(1) // never typed over, never submitted
	if len(h.wakeServer().acks) != 0 {
		t.Fatal("acked while the composer still holds a draft")
	}
	h.show(screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Reconciled {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
}

// An Enter-only send that is itself unproven leaves the line counted as typed.
func TestAnUnprovenEnterOnlySendIsNotFollowedByARetype(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	h.orca.receipts = []orcaterm.Receipt{{Accepted: true}}
	h.show(holdsLine(b.Text))
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	h.wantSends(2)
	if !h.orca.sends[1].opts.EnterOnly {
		t.Fatalf("want Enter only: %+v", h.orca.sends[1])
	}
	h.show(screen(claudeIdle))
	h.deliver(b)
	h.wantSends(2)
}

// A new message joins an unproven one that has left the composer: the old one
// is acknowledged on its own, and only the new one is typed.
func TestALaterBatchTypesOnlyWhatTheUnprovenOneDidNotCarry(t *testing.T) {
	h := newHarness(t)
	h.unprovenBatch(h.batch(5))
	h.show(screen(claudeIdle))
	o := h.deliver(h.batch(5, 6))
	h.wantSends(1)
	if o.Kind != Reconciled || o.Reason != "covered-prefix" {
		t.Fatalf("outcome %+v", o)
	}
	if a := h.ack(-1); !slices.Equal(a.through, []Through{{ChannelID: "ch-team", Seq: 5}}) {
		t.Fatalf("ack %+v", a)
	}
}

func TestALaterWakeTypesOnlyTheNewReason(t *testing.T) {
	h := newHarness(t)
	h.unprovenWake(h.wake(tick("tk1", tickAt)), tickLine)
	h.show(screen(claudeIdle))
	o := h.deliverWake(h.wake(tick("tk1", tickAt), task("ev1", 0, "Fix it")))
	h.wantSends(2)
	if o.Kind != Delivered || strings.Contains(h.orca.sends[1].text, "Check-in") || !strings.Contains(h.orca.sends[1].text, "Fix it") {
		t.Fatalf("outcome %+v sent %q", o, h.orca.sends[1].text)
	}
}

// An unrelated delivery that finds the composer empty records the earlier
// unproven one first, then types its own.
func TestAnotherDeliveryRecordsTheUnprovenLineBeforeTyping(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.unprovenWake(w, tickLine)
	h.show(screen(claudeIdle))
	if o := h.deliver(h.batch()); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(2)
	h.wantWakeRecord(w.Reasons[0].Key(), WakeTyped)
	if o := h.deliverWake(w); o.Kind != Reconciled {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(2)
}

// A line the deliverer itself erased, to type a newer one, never arrived: it
// is not counted as typed.
func TestAnUnprovenLineWeClearedOurselvesIsStillDue(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.unprovenWake(w, tickLine)
	h.show(holdsLine(tickLine), screen(claudeIdle))
	b := h.batch()
	if o := h.deliver(b); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(3) // the tick line, the backspaces, the batch
	h.show(screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Delivered {
		t.Fatalf("the erased wake must still be typed: %+v", o)
	}
	h.wantSends(4)
}

// Gate condition 1: a send Orca refused typed nothing, so it is typed later.
func TestARefusedSendIsStillTypedLater(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.orca.receipts = []orcaterm.Receipt{{ErrCode: "terminal_handle_stale"}}
	if o := h.deliverWake(w); o.Reason != HoldNotSubmitted {
		t.Fatalf("outcome %+v", o)
	}
	h.restart()
	h.show(screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(2)
}

// The memory is on disk before the confirming read, so a poller that dies
// during it does not type the line again.
func TestTheUnprovenTypingIsStoredBeforeTheConfirmingRead(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	stored := -1
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), holdsLine(b.Text))
	h.orca.onRead = func() {
		if len(h.orca.sends) == 1 && stored < 0 {
			files, _ := filepath.Glob(filepath.Join(h.state, "delivery", "unproven", "*.json"))
			stored = len(files)
		}
	}
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	if stored != 1 {
		t.Fatalf("stored before the confirm read: %d file(s), want 1", stored)
	}
}

func TestTheUnprovenMemoryHoldsNoTextAndNoProof(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	files, _ := filepath.Glob(filepath.Join(h.state, "delivery", "unproven", "*.json"))
	if len(files) != 1 {
		t.Fatalf("files %v", files)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "SECRET") || strings.Contains(string(data), "dispatch") {
		t.Fatalf("stored %s", data)
	}
}

// A state directory that cannot take the write still stops this process from
// typing the line again.
func TestAnUnstorableUnprovenTypingIsRememberedInProcess(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the test cannot write")
	}
	h := newHarness(t)
	dir := filepath.Join(h.state, "delivery", "unproven")
	if err := os.MkdirAll(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	b := h.batch()
	h.unprovenBatch(b)
	h.show(screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Reconciled {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
}

// A memory that cannot be read proves nothing either way: nothing is typed.
func TestAnUnreadableUnprovenMemoryTypesNothing(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.state, "delivery")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unproven"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if o := h.deliver(h.batch()); o.Kind != Failed || o.Reason != "records-unreadable" {
		t.Fatalf("outcome %+v", o)
	}
	h.wantNoSend()
}
