package delivery

import (
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// cli#3806: a line the poller erased was never delivered, so it stays due, also
// when the poller stops right after the backspaces or their receipt is lost.

// dieOnSend runs deliver with a poller that dies once Orca has its next send.
func (h *harness) dieOnSend(deliver func()) {
	h.t.Helper()
	h.orca.onSend = func() { panic("poller killed") }
	defer func() { h.orca.onSend = nil }()
	defer func() {
		if recover() == nil {
			h.t.Fatal("the poller was not killed")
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

// An Enter for a line we have sent backspaces for proves nothing later: an
// empty composer may be those backspaces landing.
func TestAnUnprovenEnterAfterALostClearStaysDue(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	h.orca.receipts = []orcaterm.Receipt{{ErrCode: "unparsable"}}
	h.show(holdsLine(b.Text))
	h.deliverWake(h.wake(tick("tk1", tickAt)))
	h.orca.receipts = []orcaterm.Receipt{{Accepted: true}}
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	if !h.orca.sends[2].opts.EnterOnly {
		t.Fatalf("want Enter only: %+v", h.orca.sends)
	}
	h.show(screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Delivered {
		t.Fatalf("outcome %+v, want the batch typed again", o)
	}
	h.wantSends(4)
}

// A lost clear that left the line in place: the poller submits it itself and
// sees it go, so it is delivered and not typed again.
func TestALineSubmittedAfterALostClearIsDelivered(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	h.orca.receipts = []orcaterm.Receipt{{ErrCode: "unparsable"}}
	h.show(holdsLine(b.Text))
	h.deliverWake(h.wake(tick("tk1", tickAt)))
	h.show(holdsLine(b.Text), screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(3)
	if a := h.ack(-1); a.through != nil || len(h.server.acks) != 1 {
		t.Fatalf("want one whole ack: %+v", h.server.acks)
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
