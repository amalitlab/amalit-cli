package delivery

import (
	"os"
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
	b := h.batch()
	h.orca.receipts = []orcaterm.Receipt{typing}
	h.show(screen(claudeIdle), holdsLine(b.Text))
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	h.orca.receipts = []orcaterm.Receipt{{Accepted: true}}
	h.show(holdsLine(b.Text))
	h.wantHold(h.deliverWake(h.wake(tick("tk1", tickAt))), HoldNotSubmitted)
	h.wantSends(2)
	if !h.orca.sends[1].opts.NoEnter {
		t.Fatalf("second send is not the clear: %+v", h.orca.sends)
	}
	return h, b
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
