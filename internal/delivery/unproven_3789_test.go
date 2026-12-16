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

// stuckNotProvenIdle is our line left in the composer of an agent not proven
// idle, so the pass that typed it sends no second Enter (cli#4051) and the line
// is left for a later pass.
func stuckNotProvenIdle(text string) *orcaterm.Screen {
	return &orcaterm.Screen{Source: "screen", Tail: claudeQuiet, Draft: text}
}

func (h *harness) unprovenWake(w Wake) {
	h.t.Helper()
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), stuckNotProvenIdle(tickLine))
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
			h.unprovenWake(w)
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
	h.unprovenWake(w)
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
	h.unprovenWake(h.wake(tick("tk1", tickAt)))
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
	h.unprovenWake(w)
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
	h.unprovenWake(w)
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
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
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
	// A directory where the worker's file belongs cannot be read as one.
	if err := os.MkdirAll(filepath.Join(h.state, "delivery", "unproven", workerID+".json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if o := h.deliver(h.batch()); o.Kind != Failed || o.Reason != "records-unreadable" {
		t.Fatalf("outcome %+v", o)
	}
	h.wantNoSend()
}

// A remembered screen never records an unproven line. The poller remembers this
// quiet terminal showing an empty composer; another process (a team chat post)
// then types the batch without proof, and the composer now holds a draft, with
// Orca's output stamp unmoved. Without the fresh-read guard the poller reads
// nothing, records the batch from its memory and acknowledges it.
func TestARememberedEmptyScreenSettlesNothing(t *testing.T) {
	h := newHarness(t)
	h.orca.terms[0].LastOutputAt = "stamp-1"
	poller, b := h.d, h.batch()

	h.show(screen(claudeBusy)) // empty composer, agent working
	if o := h.deliver(b); o.Kind != Deferred {
		t.Fatalf("outcome %+v", o)
	}

	h.restart() // the other process, over the same state directory
	h.unprovenBatch(b)

	h.d = poller
	h.show(foreignDraft)
	o := h.deliver(b)
	if len(h.records()) != 0 || len(h.server.acks) != 0 {
		t.Fatalf("settled on a remembered screen: %+v %+v", h.records(), h.server.acks)
	}
	if reads := h.orca.reads["term_j"]; reads != 1 || o.Reason != HoldDraft {
		t.Fatalf("want one fresh read that holds the draft: reads %d, outcome %+v", reads, o)
	}
}

// An unproven line that cannot be recorded yet is kept, and nothing is typed.
func TestASettleThatCannotBeRecordedTypesNothing(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	records := filepath.Join(h.state, "delivery", "records")
	if err := os.WriteFile(records, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// A batch would fail on reading that path before reaching the screen, so
	// the settle is driven by a wake.
	h.show(screen(claudeIdle))
	if o := h.deliverWake(h.wake(tick("tk1", tickAt))); o.Kind != Failed || o.Reason != "records-unwritable" {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
	if err := os.Remove(records); err != nil {
		t.Fatal(err)
	}
	if o := h.deliver(b); o.Kind != Reconciled {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
}

// The Enter that submits the line leaves nothing behind it to settle later.
func TestASubmittedLineLeavesNothingUnsettled(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	h.show(holdsLine(b.Text), screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
	files, _ := filepath.Glob(filepath.Join(h.state, "delivery", "unproven", "*.json"))
	if len(files) != 0 || len(h.records()) != 0 {
		t.Fatalf("left behind: %v %+v", files, h.records())
	}
}

func (h *harness) unprovenFile() string {
	return filepath.Join(h.state, "delivery", "unproven", workerID+".json")
}

// sealUnproven stops the memory's directory taking writes or removals.
func (h *harness) sealUnproven() (unseal func()) {
	h.t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		h.t.Skip("needs a directory the test cannot write")
	}
	dir := filepath.Dir(h.unprovenFile())
	if err := os.Chmod(dir, 0o500); err != nil {
		h.t.Fatal(err)
	}
	unseal = func() { _ = os.Chmod(dir, 0o700) }
	h.t.Cleanup(unseal)
	return unseal
}

// A line we erased stays due even when its file cannot be removed.
func TestAnErasedLineStaysDueWhenItsMemoryCannotBeRemoved(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.unprovenWake(w)
	var unseal func()
	h.orca.onSend = func() { unseal = h.sealUnproven() }
	h.show(holdsLine(tickLine), screen(claudeIdle))
	if o := h.deliver(h.batch()); o.Kind != Failed || o.Reason != "records-unwritable" {
		t.Fatalf("outcome %+v", o)
	}
	h.orca.onSend = nil
	unseal()
	h.show(screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Delivered {
		t.Fatalf("the erased wake must be typed again: %+v", o)
	}
}

// Once Orca takes the backspaces the line is erased, even if the screen still
// shows it on the read right after.
func TestALineStillShownAfterAnAcceptedClearStaysDue(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.unprovenWake(w)
	h.show(holdsLine(tickLine))
	h.wantHold(h.deliver(h.batch()), HoldNotSubmitted)
	h.wantSends(2) // the line and the backspaces
	h.show(screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Delivered {
		t.Fatalf("the erased wake must be typed again: %+v", o)
	}
}

// Refused backspaces keep the memory while the line can be in the composer.
// Once it is empty, a line we sent backspaces for stays due (cli#3806).
func TestARefusedClearKeepsTheMemory(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.unprovenWake(w)
	h.orca.receipts = []orcaterm.Receipt{{ErrCode: "terminal_handle_stale"}}
	h.show(holdsLine(tickLine))
	h.wantHold(h.deliver(h.batch()), HoldNotSubmitted)
	h.show(foreignDraft)
	h.wantHold(h.deliver(h.batch()), HoldDraft)
	if got, err := h.d.Unproven.list(workerID); err != nil || len(got) != 1 {
		t.Fatalf("list %+v (%v), want 1", got, err)
	}
	h.show(screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(3)
}

// A line that stays stuck is sent Enter every pass: it is remembered once.
func TestAStuckLineIsRememberedOnce(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	for range 5 {
		h.orca.receipts = []orcaterm.Receipt{{Accepted: true}}
		h.show(holdsLine(b.Text))
		h.wantHold(h.deliver(b), HoldNotSubmitted)
	}
	if got, err := h.d.Unproven.list(workerID); err != nil || len(got) != 1 {
		t.Fatalf("list %+v (%v), want 1", got, err)
	}
}

// A damaged file proves nothing was never typed: nothing is typed.
func TestADamagedUnprovenMemoryTypesNothing(t *testing.T) {
	h := newHarness(t)
	h.unprovenBatch(h.batch())
	if err := os.WriteFile(h.unprovenFile(), []byte(`[{"ranges":`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.show(screen(claudeIdle))
	if o := h.deliver(h.batch()); o.Kind != Failed || o.Reason != "records-unreadable" {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
}

// A settle that runs late never moves an acked wake record back to typed.
func TestASettleNeverDowngradesAnAckedWakeRecord(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.unprovenWake(w)
	key := w.Reasons[0].Key()
	if err := h.d.WakeRecords.Typed(workerID, w.Reasons, h.now); err != nil {
		t.Fatal(err)
	}
	if err := h.d.WakeRecords.Acked(workerID, []string{key}, h.now); err != nil {
		t.Fatal(err)
	}
	h.show(screen(claudeIdle))
	if o := h.deliver(h.batch()); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
	h.wantWakeRecord(key, WakeAcked)
}

// A typing held in memory is not held twice once the file takes it.
func TestAnUnprovenTypingIsListedOnce(t *testing.T) {
	h := newHarness(t)
	if err := os.MkdirAll(filepath.Dir(h.unprovenFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	unseal := h.sealUnproven()
	h.d.Unproven.add(workerID, unprovenTyping{BatchKey: "a"})
	unseal()
	h.d.Unproven.add(workerID, unprovenTyping{BatchKey: "b"})
	got, err := h.d.Unproven.list(workerID)
	if err != nil || len(got) != 2 {
		t.Fatalf("list %+v (%v), want 2", got, err)
	}
}

// Nor does it come back after a restart: a file that cannot be removed is
// emptied where it is.
func TestAnErasedLineStaysDueAfterARestartWhenItsMemoryCannotBeRemoved(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.unprovenWake(w)
	var unseal func()
	h.orca.onSend = func() { unseal = h.sealUnproven() }
	h.show(holdsLine(tickLine), screen(claudeIdle))
	// The removal really failed, and left the file in place and empty.
	if o := h.deliver(h.batch()); o.Kind != Failed || o.Reason != "records-unwritable" {
		t.Fatalf("outcome %+v, want the removal to fail", o)
	}
	if data, err := os.ReadFile(h.unprovenFile()); err != nil || string(data) != "[]" {
		t.Fatalf("file %q (%v), want []", data, err)
	}
	h.orca.onSend = nil
	h.restart()
	unseal()
	h.show(screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Delivered {
		t.Fatalf("the erased wake must be typed again: %+v", o)
	}
}
