package delivery

import (
	"os"
	"slices"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// cli#3825: Orca accepting the backspaces is not the composer having applied
// them. While the erased line is still shown it is neither submitted with Enter
// nor, once the composer empties, counted as typed: it stays due.

// lineLeftShown has the poller clear the batch line for a wake, Orca taking the
// backspaces while the composer still shows the line.
func lineLeftShown(t *testing.T, typing orcaterm.Receipt) (*harness, Batch) {
	t.Helper()
	h := newHarness(t)
	return h, h.leaveLineShown(typing)
}

func (h *harness) leaveLineShown(typing orcaterm.Receipt) Batch {
	t := h.t
	t.Helper()
	b := h.batch()
	before := len(h.orca.sends)
	h.orca.receipts = []orcaterm.Receipt{typing}
	h.show(screen(claudeIdle), holdsLine(b.Text))
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	h.orca.receipts = []orcaterm.Receipt{{Accepted: true}}
	h.show(holdsLine(b.Text))
	h.wantHold(h.deliverWake(h.wake(tick("tk1", tickAt))), HoldNotSubmitted)
	h.wantSends(before + 2)
	if !h.orca.sends[before+1].opts.NoEnter {
		t.Fatalf("second send is not the clear: %+v", h.orca.sends)
	}
	return b
}

// typedAgain delivers b into an empty composer: it goes out whole, once.
func (h *harness) typedAgain(b Batch) {
	h.t.Helper()
	h.show(screen(claudeIdle))
	before := len(h.orca.sends)
	if o := h.deliver(b); o.Kind != Delivered {
		h.t.Fatalf("outcome %+v, want the erased batch typed again", o)
	}
	if len(h.orca.sends) != before+1 || h.orca.sends[before].text != b.Text {
		h.t.Fatalf("sends %+v", h.orca.sends[before:])
	}
}

var erasedLineTypings = map[string]orcaterm.Receipt{
	"the typing was remembered": unprovenReceipt,
	// Nothing remembers a line whose receipt was lost, though it was typed.
	"the typing's receipt was lost": {ErrCode: "unparsable"},
}

func TestAnErasedLineStillShownIsNeverSubmittedWithEnter(t *testing.T) {
	for name, typing := range erasedLineTypings {
		for restarted, restart := range map[string]bool{"same process": false, "after a restart": true} {
			t.Run(name+", "+restarted, func(t *testing.T) {
				h, b := lineLeftShown(t, typing)
				if restart {
					h.restart()
				}
				h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
				h.show(holdsLine(b.Text))
				h.wantHold(h.deliver(b), HoldNotSubmitted)
				for _, s := range h.orca.sends[2:] {
					if !s.opts.NoEnter {
						t.Fatalf("sent with Enter a line it had erased: %+v", s)
					}
				}
				if len(h.server.acks) != 0 {
					t.Fatalf("acked a line it had erased: %+v", h.server.acks)
				}
				h.typedAgain(b)
			})
		}
	}
}

func TestAnErasedLineThatLeftTheComposerLaterStaysDue(t *testing.T) {
	for name, typing := range erasedLineTypings {
		t.Run(name, func(t *testing.T) {
			h, b := lineLeftShown(t, typing)
			h.typedAgain(b)
		})
	}
}

// A damaged memory is replaced by the mark, or a clear that was slow to show
// would leave nothing able to read the empty composer.
func TestADamagedMemoryDoesNotStopDeliveryAfterASlowClear(t *testing.T) {
	h := newHarness(t)
	h.unprovenWake(h.wake(tick("tk1", tickAt)))
	if err := os.WriteFile(h.unprovenFile(), []byte(`[{"ranges":`), 0o600); err != nil {
		t.Fatal(err)
	}
	b := h.batch()
	h.show(holdsLine(tickLine))
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	h.typedAgain(b)
}

// A memory file this process could neither remove nor empty is not read again,
// so a later clear has to store its mark anew.
func TestAMarkIsStoredAfterAMemoryThatCouldNotBeRemoved(t *testing.T) {
	h := newHarness(t)
	h.unprovenWake(h.wake(tick("tk1", tickAt)))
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
	unseal()
	b := h.leaveLineShown(orcaterm.Receipt{ErrCode: "unparsable"})
	before := len(h.orca.sends)
	h.show(holdsLine(b.Text))
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	if sent := h.orca.sends[before:]; len(sent) != 1 || !sent[0].opts.NoEnter {
		t.Fatalf("want the clear only: %+v", sent)
	}
}

// The mark is on disk before the backspaces go out, wherever the typing it
// marks was held: a restarted poller must find it (blind review of #3839).
func TestTheMarkOfATypingNotOnDiskOutlivesTheProcess(t *testing.T) {
	for name, hold := range map[string]func(*harness) Batch{
		"held in memory only": func(h *harness) Batch {
			if err := os.MkdirAll(h.d.Unproven.Dir, 0o700); err != nil {
				h.t.Fatal(err)
			}
			unseal := h.sealUnproven()
			b := h.batch()
			h.unprovenBatch(b)
			unseal()
			return b
		},
		"held in memory over a file this process no longer reads": func(h *harness) Batch {
			h.unprovenWake(h.wake(tick("tk0", tickAt)))
			var unseal func()
			h.orca.onSend = func() { unseal = h.sealUnproven() }
			h.show(holdsLine(tickLine), screen(claudeIdle))
			if o := h.deliver(h.batch()); o.Kind != Failed || o.Reason != "records-unwritable" {
				h.t.Fatalf("outcome %+v", o)
			}
			h.orca.onSend = nil
			b := h.batch()
			h.unprovenBatch(b)
			unseal()
			return b
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			b := hold(h)
			before := len(h.orca.sends)
			h.orca.receipts = []orcaterm.Receipt{{Accepted: true}}
			h.show(holdsLine(b.Text))
			// A poller that dies during the send must find the mark already.
			var atSend []unprovenTyping
			h.orca.onSend = func() {
				var err error
				if atSend, err = (&Unproven{Dir: h.d.Unproven.Dir}).list(workerID); err != nil {
					t.Error(err)
				}
			}
			h.wantHold(h.deliverWake(h.wake(tick("tk1", tickAt))), HoldNotSubmitted)
			h.orca.onSend = nil
			if !slices.ContainsFunc(atSend, erasing) {
				t.Fatalf("no mark on disk when the backspaces went out: %+v", atSend)
			}
			h.restart()
			h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
			h.wantHold(h.deliver(b), HoldNotSubmitted)
			h.wantSends(before + 2)
			for _, s := range h.orca.sends[before:] {
				if s.text != ClearKeys(b.Text) || !s.opts.NoEnter {
					t.Fatalf("want the backspaces only: %+v", s)
				}
			}
			if len(h.server.acks) != 0 {
				t.Fatalf("acked a line it had erased: %+v", h.server.acks)
			}
			h.typedAgain(b)
		})
	}
}

// A damaged file is replaced before the backspaces, so a clear whose receipt is
// lost leaves nothing that stops the next delivery.
func TestADamagedMemoryDoesNotStopDeliveryAfterALostClear(t *testing.T) {
	h := newHarness(t)
	h.unprovenWake(h.wake(tick("tk1", tickAt)))
	if err := os.WriteFile(h.unprovenFile(), []byte(`[{"ranges":`), 0o600); err != nil {
		t.Fatal(err)
	}
	b := h.batch()
	h.orca.receipts = []orcaterm.Receipt{{ErrCode: "unparsable"}}
	h.show(holdsLine(tickLine))
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	h.typedAgain(b)
}
