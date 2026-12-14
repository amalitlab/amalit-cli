package delivery

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// cli#3822: the deliverer's side of the note `team push` leaves.

func (h *harness) pushNote(draft string) (arrived, abandoned func()) {
	h.t.Helper()
	arrived, abandoned, err := NotePushErase(h.tree, draft)
	if err != nil {
		h.t.Fatal(err)
	}
	return arrived, abandoned
}

func TestNothingIsTypedOrSettledWhileAPushIsClearing(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	h.pushNote(b.Text)
	h.show(screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Deferred || o.Reason != "push-in-progress" {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
	if len(h.server.acks) != 0 {
		t.Fatalf("acked %+v", h.server.acks)
	}
}

// A push that died, or whose pid now belongs to something else, erased the line.
func TestANoteWithNoRunningPushLeavesTheLineDue(t *testing.T) {
	for name, stop := range map[string]func(*harness){
		"the push process is gone": func(h *harness) { h.d.ProcessGone = func(int) bool { return true } },
		"the note is too old": func(h *harness) {
			err := writePushErase(pushEraseFile(h.tree), pushErase{PID: os.Getpid(), At: time.Now().Add(-pushEraseLimit - time.Second)})
			if err != nil {
				h.t.Fatal(err)
			}
		},
		"the note cannot be parsed": func(h *harness) {
			if err := os.WriteFile(pushEraseFile(h.tree), []byte("{"), 0o600); err != nil {
				h.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			b := h.batch()
			h.unprovenBatch(b)
			h.pushNote(b.Text)
			stop(h)
			h.show(screen(claudeIdle))
			if o := h.deliver(b); o.Kind != Delivered {
				t.Fatalf("outcome %+v", o)
			}
			h.wantSends(2)
			if pushNoted(h.tree) {
				t.Fatal("the note was left behind")
			}
		})
	}
}

// A person's draft is not a line of ours: no note, and a line submitted before
// it is not typed again.
func TestAPushOverAPersonsDraftLeavesNoNote(t *testing.T) {
	h := newHarness(t)
	_, abandoned := h.pushNote(foreignDraft.Draft)
	abandoned()
	if pushNoted(h.tree) {
		t.Fatal("noted a person's draft")
	}
}

// A push that starts while the poller's Enter is on its way: neither the empty
// composer it reads back nor a turn the push itself started proves the line.
func TestAPushDuringASendIsNotReadAsSubmission(t *testing.T) {
	for name, receipt := range map[string]orcaterm.Receipt{
		"no turn reported": unprovenReceipt,
		"a turn reported":  {Accepted: true, TurnStarted: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			b := h.batch()
			h.unprovenBatch(b)
			h.orca.receipts = []orcaterm.Receipt{receipt}
			var abandoned func()
			h.orca.onSend = func() { _, abandoned = h.pushNote(b.Text) }
			h.show(holdsLine(b.Text), screen(claudeIdle))
			h.wantHold(h.deliver(b), HoldNotSubmitted)
			h.orca.onSend = nil
			abandoned()
			if len(h.server.acks) != 0 {
				t.Fatalf("acked %+v", h.server.acks)
			}
			h.show(screen(claudeIdle))
			if o := h.deliver(b); o.Kind != Delivered {
				t.Fatalf("outcome %+v", o)
			}
		})
	}
}

// A note that cannot be removed would mark every later typing: nothing is sent
// until it is gone.
func TestANoteThatCannotBeRemovedStopsDelivery(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	_, abandoned := h.pushNote(b.Text)
	abandoned()
	gitDir := filepath.Dir(pushEraseFile(h.tree))
	if err := os.Chmod(gitDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(gitDir, 0o700) })
	if os.WriteFile(filepath.Join(gitDir, "probe"), nil, 0o600) == nil {
		t.Skip("this user writes into a read-only directory")
	}
	h.show(screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Failed || o.Reason != "records-unwritable" {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
}
