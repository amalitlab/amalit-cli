package delivery

// hadron-cli#3971: every verdict recorded after SENDING is unconfirmed when its
// record cannot be written, and the standing read inside the lock is bounded.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// unwritable makes the verdict's file path a non-empty directory, so the atomic rename
// of the final record fails.
func (h *harness) unwritable() {
	h.t.Helper()
	p := filepath.Join(h.d.StallRecords.Dir, workerID, wakeRecordName("alarm-1"))
	_ = os.Remove(p)
	if err := os.MkdirAll(filepath.Join(p, "x"), 0o700); err != nil {
		h.t.Fatal(err)
	}
}

// Every return after the SENDING record goes through recordSent: with the final record
// unwritable each one says unconfirmed, not a failure to try again (BLIND delta F2,
// QA delta F1 on #3967). Only the Woken return was pinned before.
func TestStallEveryRecordAfterSendingIsUnconfirmedWhenItCannotBeWritten3971(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(h *harness)
		want  StallVerdict
		sends bool
	}{
		"the send was not proven (HELD_UNCONFIRMED)": {
			setup: func(h *harness) {
				h.orca.receipts = []orcaterm.Receipt{{Accepted: true, TurnStarted: false}}
				h.orca.onSend = h.unwritable
			},
			want: StallHeldUnconfirmed, sends: true,
		},
		"the second listing names another process (HELD_UNKNOWN)": {
			setup: func(h *harness) {
				lists := 0
				h.orca.onList = func() {
					lists++
					if lists == 2 {
						h.unwritable()
						terms := slices.Clone(h.orca.terms)
						terms[0].IncarnationID = "pid-new"
						h.orca.terms = terms
					}
				}
			},
			want: StallHeldUnknown,
		},
		"the third listing names another process (HELD_UNKNOWN)": {
			setup: func(h *harness) {
				lists := 0
				h.orca.onList = func() {
					lists++
					if lists == 2 {
						h.unwritable()
					}
					if lists == 3 {
						terms := slices.Clone(h.orca.terms)
						terms[0].IncarnationID = "pid-new"
						h.orca.terms = terms
					}
				}
			},
			want: StallHeldUnknown,
		},
		"output shows in the last listing (NOT_STALLED)": {
			setup: func(h *harness) {
				lists := 0
				h.orca.onList = func() {
					lists++
					if lists == 2 {
						h.unwritable()
					}
					if lists == 3 {
						h.quietFor(time.Second)
					}
				}
			},
			want: StallNotStalled,
		},
		"the last listing carries no output stamp (HELD_UNKNOWN)": {
			setup: func(h *harness) {
				lists := 0
				h.orca.onList = func() {
					lists++
					if lists == 2 {
						h.unwritable()
					}
					if lists == 3 {
						terms := slices.Clone(h.orca.terms)
						terms[0].LastOutputAt = ""
						h.orca.terms = terms
					}
				}
			},
			want: StallHeldUnknown,
		},
		"a draft appears on the second screen (HELD_DRAFT)": {
			setup: func(h *harness) {
				h.show(screen(claudeIdle), holdsLine("a person's draft"))
				lists := 0
				h.orca.onList = func() {
					lists++
					if lists == 2 {
						h.unwritable()
					}
				}
			},
			want: StallHeldDraft,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.quietFor(30 * time.Minute)
			c.setup(h)
			res, err := h.verifyStallWith(nil)
			if !errors.Is(err, ErrStallUnconfirmed) {
				t.Fatalf("err %v, want unconfirmed", err)
			}
			// The record cannot be written, so what stands is the one written before the send.
			if rec, ok, _ := h.d.StallRecords.Get(workerID, "alarm-1"); ok && rec.Verdict != stallSending {
				t.Fatalf("the record is %s, want SENDING left standing", rec.Verdict)
			}
			if res.Verdict != c.want {
				t.Fatalf("verdict %s, want %s", res.Verdict, c.want)
			}
			if !c.sends {
				h.wantNoSend()
			}
		})
	}
}

// A standing read that does not answer fails the check inside its bound, leaving no
// record, nothing typed and no unconfirmed mark, so it is tried again (BLIND F5 at
// 8153ce9d on #3967).
func TestStallStandingReadInsideTheLockIsBounded3971(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	hang := &hangingStanding{}
	done := make(chan error, 1)
	go func() {
		_, err := h.d.VerifyStall(context.Background(), StallCheck{AlarmEventID: "alarm-1", Window: stallWindow, Standing: hang, ReadTimeout: 20 * time.Millisecond}, h.r)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrStallUnconfirmed) {
			t.Fatalf("err %v, want the read's deadline and no unconfirmed mark", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the standing read held the delivery lock with no deadline")
	}
	h.wantNoSend()
	if _, ok, _ := h.d.StallRecords.Get(workerID, "alarm-1"); ok {
		t.Fatal("a record was written")
	}
}

type hangingStanding struct{}

func (hangingStanding) StallExempt(ctx context.Context, _ string) (bool, error) {
	<-ctx.Done()
	return false, ctx.Err()
}
