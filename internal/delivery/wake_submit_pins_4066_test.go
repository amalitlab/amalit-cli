package delivery

// cli#4066: pins for the guards of cli#4051's second Enter. Each test below
// fails when the one clause it names is removed from typeLineOn or
// enterWouldSubmit (checked by removing each clause in turn); none changes
// behaviour.

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// stealLock makes the next stillOwner() read false.
func (h *harness) stealLock() {
	lock := filepath.Join(h.d.LockDir, workerID+".lock")
	_ = os.WriteFile(filepath.Join(lock, "owner"), []byte(`{"pid":1}`+"\nthief"), 0o600)
}

// The idle composer shows our line, but the footer says plan mode: no Enter,
// whatever else the screen proves (cor:agt:080:12; cli#3880).
func TestNoSecondEnterInPlanMode4066(t *testing.T) {
	tail := slices.Clone(claudeIdle)
	tail[len(tail)-1] = "  ⏸ plan mode on (shift+tab to cycle)"
	planMode := &orcaterm.Screen{Source: "screen", Tail: tail, Draft: tickLine}
	if !orcaterm.InPlanMode(planMode, "claude") {
		t.Fatal("the fixture must read as plan mode")
	}
	if live, _ := orcaterm.IdleProofAt(planMode, "claude", tickAt); live != orcaterm.Idle {
		t.Fatalf("the fixture reads %v: it must be idle, or the idle clause hides the plan-mode one", live)
	}
	h := newHarness(t)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), planMode)
	h.wantWakeHeld(h.deliverWake(h.wake(tick("tk1", tickAt))))
	h.wantSends(1)
}

// The lock is lost after the send: the worker that holds it now may be typing,
// so the pass sends nothing more.
func TestNoSecondEnterWhenTheLockIsLost4066(t *testing.T) {
	h := newHarness(t)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), unsubmitted())
	h.orca.onSend = h.stealLock
	h.wantWakeHeld(h.deliverWake(h.wake(tick("tk1", tickAt))))
	h.wantSends(1)
}

// A pass that only sends Enter for the line a previous pass left (enterOnly)
// sends no second one: the Enter that fails is the one already sent.
func TestNoSecondEnterAfterAnEnterOnlySend4066(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.unprovenWake(w) // pass 1: the line is left in an agent not proven idle
	h.wantSends(1)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(unsubmitted(), unsubmitted())
	h.wantWakeHeld(h.deliverWake(w))
	h.wantSends(2)
	if s := h.orca.sends[1]; s.opts != (orcaterm.SendOptions{EnterOnly: true}) {
		t.Fatalf("second send %+v, want Enter alone", s)
	}
}

// A collapsed line whose placeholder the memory holds for a different line is
// not this line: its Enter could submit another's text.
func TestNoSecondEnterForAPasteMemoOfAnotherLine4066(t *testing.T) {
	const placeholder = "an earlier paste placeholder"
	h := newHarness(t)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.orca.onSend = func() {
		// The memory this send leaves is for another line; the screen shows its placeholder.
		h.d.Unproven.notePaste(workerID, pasteMemo{Terminal: "term_j", Paste: placeholder, LineDigest: lineDigest("another line")})
		h.orca.onSend = nil
	}
	h.show(screen(claudeIdle), holdsLine(placeholder))
	h.wantWakeHeld(h.deliverWake(h.wake(tick("tk1", tickAt))))
	h.wantSends(1)
}

// Orca does not accept the second Enter: the screen is not read again (a
// read that showed an empty composer would deliver the wake), so the hold stands.
func TestARefusedSecondEnterHolds4066(t *testing.T) {
	h := newHarness(t)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt, {Accepted: false}}
	h.show(screen(claudeIdle), unsubmitted(), screen(claudeIdle))
	o := h.deliverWake(h.wake(tick("tk1", tickAt)))
	h.wantWakeHeld(o)
	h.wantOneSendThenOneEnter(tickLine)
	if len(h.wakeServer().acks) != 0 || len(h.wakeRecords()) != 0 {
		t.Fatalf("acks %v records %+v, want none: the line is not proven submitted", h.wakeServer().acks, h.wakeRecords())
	}
	if pending, err := h.d.Unproven.list(workerID); err != nil || len(pending) == 0 {
		t.Fatalf("unproven %+v %v, want the line kept for the next pass", pending, err)
	}
}

// Pass one: the line is there and the same pass's Enter did not take, so the
// wake is held. Pass two finds our line on an idle prompt and sends Enter
// alone, never the text again, and the wake is delivered.
func TestAHeldWakeLineIsSubmittedByEnterAloneOnTheNextPass4066(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt, unprovenReceipt}
	h.show(screen(claudeIdle), unsubmitted(), unsubmitted())
	h.wantWakeHeld(h.deliverWake(w))
	h.wantOneSendThenOneEnter(tickLine)

	h.show(unsubmitted(), screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Delivered {
		t.Fatalf("pass two outcome %+v, want delivered", o)
	}
	h.wantSends(3)
	if s := h.orca.sends[2]; s.opts != (orcaterm.SendOptions{EnterOnly: true}) {
		t.Fatalf("third send %+v, want Enter alone", s)
	}
	if len(h.wakeServer().acks) != 1 {
		t.Fatalf("acks %v, want one", h.wakeServer().acks)
	}
}
