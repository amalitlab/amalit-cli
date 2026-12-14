package delivery

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// cli#3841: a long typed line is shown as a paste placeholder that carries none
// of its text. The deliverer remembers the placeholder it saw right after
// typing, and takes that exact one, on that terminal, as its own line.

const (
	claudePaste = "[Pasted text #3]"
	// One Backspace, the whole placeholder.
	oneBackspace = "\x7f"
)

func (h *harness) longBatch(seqs ...int) Batch {
	b := h.batch(seqs...)
	b.Text += " " + strings.Repeat("long ", 240)
	return b
}

// collapsed types b into an empty composer that then shows paste.
func (h *harness) collapsed(b Batch, paste string) {
	h.t.Helper()
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), holdsLine(paste))
	h.wantHold(h.deliver(b), HoldNotSubmitted)
}

func TestACollapsedLineIsSubmittedWithEnterNotRetyped(t *testing.T) {
	for name, restart := range map[string]bool{"same process": false, "after a poller restart": true} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			b := h.longBatch()
			h.collapsed(b, claudePaste)
			if restart {
				h.restart()
			}
			h.show(holdsLine(claudePaste), screen(claudeIdle))
			o := h.deliver(b)
			if o.Kind != Delivered {
				t.Fatalf("outcome %+v, want delivered", o)
			}
			h.wantSends(2)
			if s := h.orca.sends[1]; !s.opts.EnterOnly {
				t.Fatalf("second send %+v, want Enter only", s)
			}
		})
	}
}

func TestACollapsedCodexLineIsOurs(t *testing.T) {
	h := newHarness(t)
	h.orca.terms[0].AgentIdentity = ptr("codex")
	h.r.TUI = "codex"
	b := h.longBatch()
	b.Text += " — é 😀"
	// Codex counts code points, neither bytes nor UTF-16 units.
	codexPaste := fmt.Sprintf("[Pasted Content %d chars]", utf8.RuneCountInString(b.Text))
	shown := &orcaterm.Screen{Source: "screen", Tail: codexIdle, Draft: codexPaste}
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(codexIdle), shown)
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	h.show(shown, screen(codexIdle))
	if o := h.deliver(b); o.Kind != Delivered {
		t.Fatalf("outcome %+v, want delivered", o)
	}
	h.wantSends(2)
}

// A newer line: the placeholder is erased, the new line typed, and the erased
// one is not acknowledged.
func TestAnOlderCollapsedLineIsClearedBeforeTheNewOne(t *testing.T) {
	h := newHarness(t)
	old, next := h.longBatch(5), h.longBatch(5, 6)
	h.collapsed(old, claudePaste)
	h.show(holdsLine(claudePaste), screen(claudeIdle))
	o := h.deliver(next)
	if o.Kind != Delivered {
		t.Fatalf("outcome %+v, want delivered", o)
	}
	h.wantSends(3)
	if s := h.orca.sends[1]; s.text != oneBackspace || !s.opts.NoEnter {
		t.Fatalf("second send %+v, want the placeholder's clear", s)
	}
	if s := h.orca.sends[2]; s.text != next.Text {
		t.Fatalf("third send %+v, want the new line", s)
	}
	if len(h.server.acks) != 1 {
		t.Fatalf("acks %+v, want the new batch's only", h.server.acks)
	}
}

func TestACollapsedLineStillShownAfterTheClearStaysOurs(t *testing.T) {
	h := newHarness(t)
	old, next := h.longBatch(5), h.longBatch(5, 6)
	h.collapsed(old, claudePaste)
	h.show(holdsLine(claudePaste))
	h.wantHold(h.deliver(next), HoldNotSubmitted)
	h.restart()
	h.show(holdsLine(claudePaste), screen(claudeIdle))
	if o := h.deliver(next); o.Kind != Delivered {
		t.Fatalf("outcome %+v, want the clear repeated and delivered", o)
	}
	h.wantSends(4)
}

func TestAPasteWeDidNotSeeAfterTypingIsSomeoneElses(t *testing.T) {
	for name, arrange := range map[string]func(*harness, Batch) *orcaterm.Screen{
		"nothing typed yet": func(*harness, Batch) *orcaterm.Screen { return holdsLine(claudePaste) },
		"another number": func(h *harness, b Batch) *orcaterm.Screen {
			h.collapsed(b, claudePaste)
			return holdsLine("[Pasted text #4]")
		},
		"text typed after ours": func(h *harness, b Batch) *orcaterm.Screen {
			h.collapsed(b, claudePaste)
			return holdsLine(claudePaste + " and more")
		},
		"another terminal": func(h *harness, b Batch) *orcaterm.Screen {
			h.collapsed(b, claudePaste)
			h.orca.terms[0].Handle = "term_k"
			h.orca.screens["term_k"] = []*orcaterm.Screen{holdsLine(claudePaste)}
			return holdsLine(claudePaste)
		},
		"text added, then taken away again": func(h *harness, b Batch) *orcaterm.Screen {
			h.collapsed(b, claudePaste)
			h.show(holdsLine(claudePaste + " and more"))
			h.deliver(b)
			return holdsLine(claudePaste)
		},
		"the composer read empty in between": func(h *harness, b Batch) *orcaterm.Screen {
			h.collapsed(b, claudePaste)
			h.show(screen(claudeIdle))
			h.deliver(b)
			return holdsLine(claudePaste)
		},
		"someone else's draft was there in between": func(h *harness, b Batch) *orcaterm.Screen {
			h.collapsed(b, claudePaste)
			h.show(foreignDraft)
			h.deliver(b)
			return holdsLine(claudePaste)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			b := h.longBatch(5)
			shown := arrange(h, b)
			before := len(h.orca.sends)
			h.show(shown)
			next := h.longBatch(5, 6)
			if o := h.deliver(next); o.Kind != Held || o.Reason != HoldDraft {
				t.Fatalf("outcome %+v, want held draft", o)
			}
			h.wantSends(before)
		})
	}
}

// Only the send that typed the line says which placeholder is ours.
func TestAPlaceholderAfterAnEnterOnlySendIsNotAdopted(t *testing.T) {
	h := newHarness(t)
	b := h.longBatch()
	h.collapsed(b, claudePaste)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(holdsLine(claudePaste), holdsLine("[Pasted text #9]"))
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	h.show(holdsLine("[Pasted text #9]"))
	before := len(h.orca.sends)
	if o := h.deliver(b); o.Kind != Held || o.Reason != HoldDraft {
		t.Fatalf("outcome %+v, want held draft", o)
	}
	h.wantSends(before)
}

// What the confirming read shows is adopted only when it is a placeholder.
func TestADraftSeenAfterTypingIsNotAdopted(t *testing.T) {
	h := newHarness(t)
	b := h.longBatch()
	h.collapsed(b, "my half-written question")
	before := len(h.orca.sends)
	h.show(foreignDraft)
	if o := h.deliver(b); o.Kind != Held || o.Reason != HoldDraft {
		t.Fatalf("outcome %+v, want held draft", o)
	}
	h.wantSends(before)
}

// A later line replaces the memory, even when it did not collapse.
func TestTypingAnotherLineForgetsThePlaceholder(t *testing.T) {
	h := newHarness(t)
	old, next := h.longBatch(5), h.batch(5, 6)
	h.collapsed(old, claudePaste)
	h.orca.receipts = []orcaterm.Receipt{{Accepted: true}, unprovenReceipt}
	h.show(holdsLine(claudePaste), screen(claudeIdle), holdsLine(next.Text))
	h.wantHold(h.deliver(next), HoldNotSubmitted)
	before := len(h.orca.sends)
	h.show(holdsLine(claudePaste))
	if o := h.deliver(next); o.Kind != Held || o.Reason != HoldDraft {
		t.Fatalf("outcome %+v, want held draft", o)
	}
	h.wantSends(before)
}

func TestAnUnreadableConfirmingReadAdoptsNothing(t *testing.T) {
	h := newHarness(t)
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), nil)
	h.wantHold(h.deliver(h.longBatch()), HoldNotSubmitted)
	h.show(holdsLine(claudePaste))
	if o := h.deliver(h.longBatch()); o.Kind != Held || o.Reason != HoldDraft {
		t.Fatalf("outcome %+v, want held draft", o)
	}
	h.wantSends(1)
}

// wantForeign: the placeholder is held as a draft, and no key goes out.
func (h *harness) wantForeign(b Batch, shown *orcaterm.Screen) {
	h.t.Helper()
	before := len(h.orca.sends)
	h.show(shown)
	if o := h.deliver(b); o.Kind != Held || o.Reason != HoldDraft {
		h.t.Fatalf("outcome %+v, want held draft", o)
	}
	h.wantSends(before)
}

func TestACodexPlaceholderOfAnotherLengthIsNotAdopted(t *testing.T) {
	h := newHarness(t)
	h.orca.terms[0].AgentIdentity = ptr("codex")
	h.r.TUI = "codex"
	b := h.longBatch()
	other := &orcaterm.Screen{Source: "screen", Tail: codexIdle, Draft: fmt.Sprintf("[Pasted Content %d chars]", utf8.RuneCountInString(b.Text)+1)}
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(codexIdle), other)
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	h.wantForeign(b, other)
}

func TestAPlaceholderOnAnUnusableScreenIsNotAdopted(t *testing.T) {
	h := newHarness(t)
	b := h.longBatch()
	h.orca.receipts = []orcaterm.Receipt{unprovenReceipt}
	h.show(screen(claudeIdle), &orcaterm.Screen{Source: "scrollback", Draft: claudePaste})
	h.wantHold(h.deliver(b), HoldNotSubmitted)
	h.wantForeign(b, holdsLine(claudePaste))
}

// Whatever the receipt says, a collapsed line is delivered only once the
// composer is read empty.
func TestACollapsedLineIsConfirmedEvenWhenTheReceiptSaysTurnStarted(t *testing.T) {
	h := newHarness(t)
	b := h.longBatch()
	h.collapsed(b, claudePaste)
	h.orca.receipts = []orcaterm.Receipt{{Accepted: true, TurnStarted: true}}
	h.show(holdsLine(claudePaste))
	h.wantHold(h.deliver(b), HoldNotSubmitted)
}

func TestASubmittedPlaceholderIsForgottenAtOnce(t *testing.T) {
	for name, restart := range map[string]bool{"same process": false, "after a poller restart": true} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			b := h.longBatch(5)
			h.collapsed(b, claudePaste)
			h.show(holdsLine(claudePaste), screen(claudeIdle))
			if o := h.deliver(b); o.Kind != Delivered {
				t.Fatalf("outcome %+v, want delivered", o)
			}
			if restart {
				h.restart()
			}
			h.wantForeign(h.longBatch(5, 6), holdsLine(claudePaste))
		})
	}
}

func TestAPlaceholderForgottenFromAFileThatCannotBeRemovedStaysForgotten(t *testing.T) {
	h := newHarness(t)
	b := h.longBatch()
	h.collapsed(b, claudePaste)
	unseal := h.sealUnproven()
	defer unseal()
	h.show(foreignDraft)
	h.deliver(b)
	h.restart()
	h.wantForeign(b, holdsLine(claudePaste))
}

func TestTheCollapsedLineMemoryHoldsNoText(t *testing.T) {
	h := newHarness(t)
	h.collapsed(h.longBatch(), claudePaste)
	files, err := os.ReadDir(h.d.Unproven.Dir)
	if err != nil {
		t.Fatal(err)
	}
	all := ""
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(h.d.Unproven.Dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		all += string(data)
	}
	if !strings.Contains(all, claudePaste) {
		t.Fatalf("the placeholder is not stored: %s", all)
	}
	for _, secret := range []string{"dispatch", "long long", "SECRET"} {
		if strings.Contains(all, secret) {
			t.Errorf("stored %q: %s", secret, all)
		}
	}
}
