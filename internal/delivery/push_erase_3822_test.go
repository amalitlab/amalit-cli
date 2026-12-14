package delivery

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// cli#3822: the deliverer's side of the note `team push` leaves.

// pushNote is what a push that has let the composer go leaves behind.
func (h *harness) pushNote(draft string) (arrived func()) {
	h.t.Helper()
	arrived, err := NotePushErase(h.tree, draft)
	if err != nil {
		h.t.Fatal(err)
	}
	return arrived
}

// sealGitDir makes the worktree's git directory read-only.
func (h *harness) sealGitDir() {
	h.t.Helper()
	dir := composerDir(h.tree)
	if err := os.Chmod(dir, 0o500); err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if os.WriteFile(filepath.Join(dir, "probe"), nil, 0o600) == nil {
		h.t.Skip("this user writes into a read-only directory")
	}
}

func TestNothingIsReadOrTypedWhileAPushHoldsTheComposer(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	release, err := ClaimComposer(h.tree)
	if err != nil {
		t.Fatal(err)
	}
	h.show(screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Deferred || o.Reason != "push-in-progress" {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
	if len(h.server.acks) != 0 {
		t.Fatalf("acked %+v", h.server.acks)
	}
	release()
	if o := h.deliver(b); o.Kind != Reconciled {
		t.Fatalf("outcome %+v: nothing was noted", o)
	}
}

// A push cannot clear or note anything while a send is on its way, whether it
// types the line or submits it.
func TestAPushCannotClaimTheComposerDuringASend(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	var during []error
	h.orca.onSend = func() {
		_, err := ClaimComposer(h.tree)
		during = append(during, err)
	}
	h.unprovenBatch(b)
	h.orca.receipts = []orcaterm.Receipt{{Accepted: true, TurnStarted: true}}
	h.show(holdsLine(b.Text))
	h.deliver(b)
	if len(during) != 2 || !errors.Is(during[0], ErrBusy) || !errors.Is(during[1], ErrBusy) {
		t.Fatalf("claims during the sends: %v", during)
	}
	release, err := ClaimComposer(h.tree)
	if err != nil {
		t.Fatalf("still held afterwards: %v", err)
	}
	release()
}

// A push that failed or died left its note.
func TestANoteLeftByAPushLeavesTheLineDue(t *testing.T) {
	for name, spoil := range map[string]func(*harness){
		"left as written": func(*harness) {},
		"cannot be parsed": func(h *harness) {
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
			spoil(h)
			h.show(screen(claudeIdle))
			if o := h.deliver(b); o.Kind != Delivered {
				t.Fatalf("outcome %+v", o)
			}
			h.wantSends(2)
			if _, err := os.Lstat(pushEraseFile(h.tree)); !os.IsNotExist(err) {
				t.Fatalf("the note was left behind: %v", err)
			}
		})
	}
}

// A person's draft is not a line of ours: no note, and a line submitted before
// it is not typed again.
func TestAPushOverAPersonsDraftLeavesNoNote(t *testing.T) {
	h := newHarness(t)
	h.pushNote(foreignDraft.Draft)
	if _, err := os.Lstat(pushEraseFile(h.tree)); !os.IsNotExist(err) {
		t.Fatalf("noted a person's draft: %v", err)
	}
}

// A push that delivered the line but cannot remove its note does not make the
// line due again.
func TestANoteThatCannotBeRemovedAfterArrivalChangesNothing(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	arrived := h.pushNote(b.Text)
	h.sealGitDir()
	arrived()
	h.show(screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Reconciled {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
}

// A note that cannot be removed would mark every later typing: nothing is sent
// until it is gone.
func TestANoteThatCannotBeRemovedStopsDelivery(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	h.pushNote(b.Text)
	h.sealGitDir()
	h.show(screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Failed || o.Reason != "records-unwritable" {
		t.Fatalf("outcome %+v", o)
	}
	h.wantSends(1)
}

// A fresh line whose send reports a turn: no push can have noted it on the way,
// so the receipt is this line's own.
func TestAPushCannotClaimTheComposerDuringAFreshSendWithATurn(t *testing.T) {
	h := newHarness(t)
	var during error
	h.orca.onSend = func() { _, during = ClaimComposer(h.tree) }
	h.orca.receipts = []orcaterm.Receipt{{Accepted: true, TurnStarted: true}}
	if o := h.deliver(h.batch()); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
	if !errors.Is(during, ErrBusy) {
		t.Fatalf("claim during the send: %v", during)
	}
}

// A newer note cannot replace the one a deliverer is reading and removing: push
// writes one only under the claim, which the deliverer holds from before.
func TestNoNewerNoteCanBeWrittenWhileADelivererHandlesOne(t *testing.T) {
	h := newHarness(t)
	b := h.batch()
	h.unprovenBatch(b)
	h.pushNote(b.Text)
	var during []error
	h.orca.onRead = func() {
		_, err := ClaimComposer(h.tree)
		during = append(during, err)
	}
	h.show(screen(claudeIdle))
	if o := h.deliver(b); o.Kind != Delivered {
		t.Fatalf("outcome %+v", o)
	}
	if len(during) == 0 {
		t.Fatal("the screen was not read")
	}
	for _, err := range during {
		if !errors.Is(err, ErrBusy) {
			t.Fatalf("claims during the pass: %v", during)
		}
	}
}
