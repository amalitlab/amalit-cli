package delivery

import (
	"os"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// cli#3806: a line the poller erased was never delivered, so it stays due, also
// when the poller stops right after the backspaces or their receipt is lost.

// pollerKilled is the panic dieOnSend injects; any other one is a real failure.
type pollerKilled struct{}

// dieOnSend runs deliver with a poller that dies once Orca has its next send.
func (h *harness) dieOnSend(deliver func()) {
	h.t.Helper()
	h.orca.onSend = func() { panic(pollerKilled{}) }
	defer func() { h.orca.onSend = nil }()
	defer func() {
		switch r := recover(); r.(type) {
		case pollerKilled:
		case nil:
			h.t.Fatal("the poller was not killed")
		default:
			panic(r)
		}
	}()
	deliver()
}

func TestAnErasedLineStaysDue(t *testing.T) {
	for name, clear := range map[string]func(*harness, Wake){
		"control: clear accepted": func(h *harness, w Wake) { h.deliverWake(w) },
		"poller dies right after the backspaces": func(h *harness, w Wake) {
			h.dieOnSend(func() { h.deliverWake(w) })
		},
		"clear lands but the receipt is lost": func(h *harness, w Wake) {
			h.orca.receipts = []orcaterm.Receipt{{ErrCode: "unparsable"}}
			h.deliverWake(w)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			b := h.batch()
			h.unprovenBatch(b)
			h.show(holdsLine(b.Text), screen(claudeIdle))
			clear(h, h.wake(tick("tk1", tickAt)))
			if len(h.orca.sends) < 2 || !h.orca.sends[1].opts.NoEnter {
				t.Fatalf("second send is not the clear: %+v", h.orca.sends)
			}
			h.restart()
			h.show(screen(claudeIdle))
			before := len(h.orca.sends)
			if o := h.deliver(b); o.Kind != Delivered {
				t.Fatalf("outcome %+v, want the erased batch typed again", o)
			}
			if len(h.orca.sends) != before+1 || h.orca.sends[before].text != b.Text {
				t.Fatalf("sends %+v", h.orca.sends[before:])
			}
		})
	}
}

// A marked line still shown is never submitted with Enter: the backspaces may
// be buffered ahead of it, and Enter reports no turn. It is erased and typed
// afresh, by a send whose outcome is observed.
func TestAMarkedLineStillShownIsErasedAndTypedAfresh(t *testing.T) {
	for name, mark := range map[string]func(*harness){
		"the receipt was lost": func(h *harness) {
			h.orca.receipts = []orcaterm.Receipt{{ErrCode: "unparsable"}}
			h.show(holdsLine(h.batch().Text))
			h.deliverWake(h.wake(tick("tk1", tickAt)))
		},
		"the poller died before the backspaces": func(h *harness) {
			if err := h.d.Unproven.markErasing(workerID); err != nil {
				h.t.Fatal(err)
			}
			h.restart()
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			b := h.batch()
			h.unprovenBatch(b)
			mark(h)
			before := len(h.orca.sends)
			h.show(holdsLine(b.Text), screen(claudeIdle))
			if o := h.deliver(b); o.Kind != Delivered {
				t.Fatalf("outcome %+v", o)
			}
			sent := h.orca.sends[before:]
			if len(sent) != 2 || !sent[0].opts.NoEnter || sent[1].text != b.Text || sent[1].opts.EnterOnly {
				t.Fatalf("want the clear then the line: %+v", sent)
			}
			if a := h.ack(-1); a.through != nil || len(h.server.acks) != 1 {
				t.Fatalf("want one whole ack: %+v", h.server.acks)
			}
		})
	}
}

// The line typed afresh is a new one: unproven, it counts as typed again.
func TestALineTypedAfreshAfterAMarkIsNotTypedTwice(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	h.orca.receipts = []orcaterm.Receipt{{ErrCode: "terminal_handle_stale"}}
	h.show(holdsLine(b.Text))
	h.deliverWake(h.wake(tick("tk1", tickAt)))
	h.orca.receipts = []orcaterm.Receipt{{Accepted: true}, unprovenReceipt}
	h.show(holdsLine(b.Text), screen(claudeIdle), holdsLine(b.Text))
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	h.wantSends(4)
	h.show(screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Reconciled {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(4)
}

// A mark that could not be stored sends no backspaces, so it marks nothing,
// in this process either.
func TestAFailedMarkMarksNothing(t *testing.T) {
	h := newHarness(t)
	h.d.Unproven.add(workerID, unprovenTyping{BatchKey: "on-disk"})
	unseal := h.sealUnproven()
	h.d.Unproven.add(workerID, unprovenTyping{BatchKey: "in-memory"})
	if err := h.d.Unproven.markErasing(workerID); err == nil {
		t.Fatal("the mark was stored in a sealed directory")
	}
	unseal()
	got, err := h.d.Unproven.list(workerID)
	if err != nil || len(got) != 2 || got[0].Erasing || got[1].Erasing {
		t.Fatalf("list %+v (%v), want two unmarked", got, err)
	}
}

// If the memory cannot record that a line is being erased, it is not erased.
func TestAClearThatCannotBeRememberedIsNotSent(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.unprovenWake(w)
	unseal := h.sealUnproven()
	h.show(holdsLine(tickLine))
	if o := h.deliver(h.batch()); o.Kind != Failed || o.Reason != "records-unwritable" {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
	unseal()
	h.show(screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Reconciled {
		t.Fatalf("outcome %+v: nothing was erased", o)
	}
}

// A memory held only in this process is marked too, on disk, before any key.
func TestAnUnstorableTypingWeClearStaysDue(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	if err := os.MkdirAll(h.d.Unproven.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	unseal := h.sealUnproven()
	h.unprovenWake(w)
	h.show(holdsLine(tickLine))
	if o := h.deliver(h.batch()); o.Kind != Failed || o.Reason != "records-unwritable" {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1) // the mark could not be stored: no key
	unseal()
	h.orca.receipts = []orcaterm.Receipt{{ErrCode: "unparsable"}}
	h.wantHold(h.deliver(h.batch()), HoldNotSubmitted)
	h.show(screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Delivered {
		t.Fatalf("outcome %+v, want the erased wake typed again", o)
	}
}

// Nothing is settled from a damaged file, so it does not stop the clear that
// removes it.
func TestADamagedMemoryDoesNotStopTheClear(t *testing.T) {
	h := newHarness(t)
	h.unprovenWake(h.wake(tick("tk1", tickAt)))
	if err := os.WriteFile(h.unprovenFile(), []byte(`[{"ranges":`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.show(holdsLine(tickLine), screen(claudeIdle))
	if o := h.deliver(h.batch()); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
}

// When the file can be neither removed nor emptied, its mark still keeps a
// restarted poller from acknowledging the erased line.
func TestAnErasedLineIsNeverAckedFromAFileThatCannotBeTouched(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.unprovenWake(w)
	var unseal func()
	h.orca.onSend = func() {
		unseal = h.sealUnproven()
		if err := os.Chmod(h.unprovenFile(), 0o400); err != nil {
			t.Fatal(err)
		}
	}
	h.show(holdsLine(tickLine), screen(claudeIdle))
	if o := h.deliver(h.batch()); o.Kind != Failed || o.Reason != "records-unwritable" {
		t.Fatalf("outcome %+v", o)
	}
	h.orca.onSend = nil
	h.restart()
	h.show(screen(claudeIdle))
	// Still unremovable: nothing is acked, and nothing typed until it is.
	if o := h.deliverWake(w); o.Kind != Failed || o.Reason != "records-unwritable" {
		t.Fatalf("outcome %+v", o)
	}
	if acks := h.wakeServer().acks; len(acks) != 0 {
		t.Fatalf("acked the erased wake: %v", acks)
	}
	unseal()
	if o := h.deliverWake(w); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
}

// A memory that cannot be read cannot say the line is unmarked: no keys at all
// for the line being delivered, neither Enter nor the clear.
func TestADamagedMemorySendsNoKeysForTheLineItHolds(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	if err := os.WriteFile(h.unprovenFile(), []byte(`[{"ranges":`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.show(holdsLine(b.Text), screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Failed || o.Reason != "records-unreadable" {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
}
