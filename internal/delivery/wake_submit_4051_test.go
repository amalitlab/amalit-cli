package delivery

// cli#4051: the host typed its wake line on an idle Claude prompt and the Enter
// that went with it did not submit it. It sends Enter alone once, in the same
// pass, and only when a fresh read shows that very line on an idle screen. The
// text is never typed twice (cor:agt:080:12).

import (
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// unsubmitted is the screen after a send whose Enter did nothing: the line in an
// idle Claude composer.
func unsubmitted() *orcaterm.Screen {
	return &orcaterm.Screen{Source: "screen", Tail: claudeIdle, Draft: tickLine}
}

func (h *harness) wantOneSendThenOneEnter(text string) {
	h.t.Helper()
	h.wantSends(2)
	if s := h.orca.sends[0]; s.text != text || s.opts.EnterOnly || s.opts.NoEnter {
		h.t.Fatalf("first send %+v, want the line with Enter", s)
	}
	if s := h.orca.sends[1]; s.opts != (orcaterm.SendOptions{EnterOnly: true}) {
		h.t.Fatalf("second send %+v, want Enter alone", s)
	}
}

// A wake's hold is local: nothing is reported to the server.
func (h *harness) wantWakeHeld(o Outcome) {
	h.t.Helper()
	if o.Kind != Held || o.Reason != HoldNotSubmitted {
		h.t.Fatalf("outcome %+v, want held not-submitted", o)
	}
}

func TestAnUnsubmittedWakeLineIsSubmittedWithOneEnter4051(t *testing.T) {
	h := newHarness(t)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), unsubmitted(), screen(claudeIdle))
	o := h.deliverWake(h.wake(tick("tk1", tickAt)))
	if o.Kind != Delivered {
		t.Fatalf("outcome %+v, want delivered", o)
	}
	h.wantOneSendThenOneEnter(tickLine)
	if len(h.wakeServer().acks) != 1 {
		t.Fatalf("acks %v, want one", h.wakeServer().acks)
	}
	if pending, err := h.d.Unproven.list(workerID); err != nil || len(pending) != 0 {
		t.Fatalf("unproven %+v %v, want none", pending, err)
	}
}

func TestAnUnsubmittedCollapsedWakeLineIsSubmittedWithOneEnter4051(t *testing.T) {
	h := newHarness(t)
	w := h.wake(tick("tk1", tickAt))
	w.TickText = strings.Repeat("long ", 240)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), holdsLine(claudePaste), screen(claudeIdle))
	if o := h.deliverWake(w); o.Kind != Delivered {
		t.Fatalf("outcome %+v, want delivered", o)
	}
	h.wantSends(2)
	if s := h.orca.sends[1]; !s.opts.EnterOnly {
		t.Fatalf("second send %+v, want Enter only", s)
	}
}

// One Enter, never a loop, and the text never again: the hold stands when the
// line is still there.
func TestAWakeLineStillShownAfterTheEnterIsHeld4051(t *testing.T) {
	h := newHarness(t)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), unsubmitted())
	o := h.deliverWake(h.wake(tick("tk1", tickAt)))
	h.wantWakeHeld(o)
	h.wantOneSendThenOneEnter(tickLine)
	if len(h.wakeRecords()) != 0 || len(h.wakeServer().acks) != 0 {
		t.Fatalf("records %+v acks %v, want none", h.wakeRecords(), h.wakeServer().acks)
	}
}

func TestNoSecondEnterUnlessTheScreenShowsOurLineAtAnIdlePrompt4051(t *testing.T) {
	cases := map[string]*orcaterm.Screen{
		"a menu":                              screen([]string{"Do you want to proceed?", "❯ 1. Yes", "  2. No, and tell Claude what to do differently (esc)"}),
		"a busy agent":                        {Source: "screen", Tail: claudeBusy, Draft: tickLine},
		"an idle state nothing proves":        {Source: "screen", Tail: claudeQuiet, Draft: tickLine},
		"a person's text":                     screen(claudeDraft),
		"a line of ours that is not this one": {Source: "screen", Tail: claudeIdle, Draft: "[hadron tick] Check-in tk2: scheduled check-in."},
		"text added after our line":           {Source: "screen", Tail: claudeIdle, Draft: tickLine + " and more"},
		"an unread screen":                    nil,
	}
	for name, after := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
			h.show(screen(claudeIdle), after)
			h.wantWakeHeld(h.deliverWake(h.wake(tick("tk1", tickAt))))
			h.wantSends(1)
		})
	}
}

// Only the wake line, and only Claude: what was reported, on the interface where
// Enter alone is proven.
func TestTheSecondEnterIsForClaudeWakeLines4051(t *testing.T) {
	t.Run("a message batch", func(t *testing.T) {
		h := newHarness(t)
		b := h.batch()
		h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
		h.show(screen(claudeIdle), screen(claudeTyped(b.Text)))
		h.wantHold(h.deliver(b), HoldNotSubmitted)
		h.wantSends(1)
	})
	t.Run("Enter alone unproven", func(t *testing.T) {
		h := newHarness(t)
		h.d.Caps = Capabilities{}
		h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
		h.show(screen(claudeIdle), unsubmitted())
		h.wantWakeHeld(h.deliverWake(h.wake(tick("tk1", tickAt))))
		h.wantSends(1)
	})
	t.Run("Codex", func(t *testing.T) {
		h := newHarness(t)
		h.orca.terms[0].AgentIdentity = ptr("codex")
		h.r.TUI = "codex"
		h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
		h.show(screen(codexIdle), &orcaterm.Screen{Source: "screen", Tail: codexIdle, Draft: tickLine})
		h.wantWakeHeld(h.deliverWake(h.wake(tick("tk1", tickAt))))
		h.wantSends(1)
	})
}
