package delivery

// cli#4066: one pin for each guard of cli#4051's second Enter.

import (
	"context"
	"slices"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// inPlanMode is the captured plan-mode screen holding our wake line in its composer.
func inPlanMode(t *testing.T) *orcaterm.Screen {
	sc := manualScreen3863(t, "plan-mode")
	return &orcaterm.Screen{Source: sc.Source, Tail: slices.Clone(sc.Tail), Draft: tickLine}
}

func TestNoSecondEnterInPlanMode4066(t *testing.T) {
	h := newHarness(t)
	after := inPlanMode(t)
	// Everything else the second Enter asks for holds on this screen.
	if live, _ := orcaterm.IdleProofAt(after, "claude", h.now); live != orcaterm.Idle {
		t.Fatalf("liveness %v: the screen must be idle for this to pin plan mode", live)
	}
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), after)
	h.wantWakeHeld(h.deliverWake(h.wake(tick("tk1", tickAt))))
	h.wantSends(1)
}

// The lock is lost while the line is being typed: no further key.
func TestNoSecondEnterOnceTheLockIsLost4066(t *testing.T) {
	h := newHarness(t)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), unsubmitted())
	h.wakeServer()
	o := h.d.deliverWakeLocked(context.Background(), h.wake(tick("tk1", tickAt)), h.r,
		func() bool { return len(h.orca.sends) == 0 })
	h.wantWakeHeld(o)
	h.wantSends(1)
}

// A later pass that only presses Enter does not press it twice.
func TestAnEnterOnlyPassSendsOneEnter4066(t *testing.T) {
	h := newHarness(t)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(unsubmitted())
	h.wantWakeHeld(h.deliverWake(h.wake(tick("tk1", tickAt))))
	h.wantSends(1)
	if s := h.orca.sends[0]; !s.opts.EnterOnly {
		t.Fatalf("send %+v, want Enter only", s)
	}
}

// A placeholder counts only when it was left for this very line. The typing
// send always records its own line first, so the check is pinned on the method.
func TestASecondEnterNeedsThePlaceholderOfThisLine4066(t *testing.T) {
	h := newHarness(t)
	sc := holdsLine(claudePaste)
	would := func(remembered string) bool {
		h.d.Unproven.notePaste(workerID, pasteMemo{Terminal: "term_j", Paste: claudePaste, LineDigest: lineDigest(remembered)})
		return h.d.enterWouldSubmit(sc, "claude", "term_j", workerID, tickLine, orcaterm.ComposerDraft, "")
	}
	if !would(tickLine) {
		t.Fatal("this line's placeholder: want the Enter")
	}
	if would("another line") {
		t.Fatal("another line's placeholder: want no Enter")
	}
}

// Orca refuses the second Enter: the screen is not read again, so a composer
// that has emptied in the meantime proves nothing about this pass.
func TestARefusedSecondEnterHolds4066(t *testing.T) {
	h := newHarness(t)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt, {ErrCode: "terminal_handle_stale"}}
	h.show(screen(claudeIdle), unsubmitted(), screen(claudeIdle))
	h.wantWakeHeld(h.deliverWake(h.wake(tick("tk1", tickAt))))
	h.wantOneSendThenOneEnter(tickLine)
	if len(h.wakeRecords()) != 0 || len(h.wakeServer().acks) != 0 {
		t.Fatalf("records %+v acks %v, want none", h.wakeRecords(), h.wakeServer().acks)
	}
}

// Still there after the same-pass Enter, on an idle prompt: the next pass
// sends Enter alone, never the text.
func TestTheNextPassAfterAHeldSecondEnterSendsEnterAlone4066(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), unsubmitted())
	h.wantWakeHeld(h.deliverWake(w))
	h.wantOneSendThenOneEnter(tickLine)
	h.show(unsubmitted(), screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Delivered {
		t.Fatalf("next pass %+v, want delivered", o)
	}
	h.wantSends(3)
	if s := h.orca.sends[2]; s.opts != (orcaterm.SendOptions{EnterOnly: true}) {
		t.Fatalf("third send %+v, want Enter alone", s)
	}
}
