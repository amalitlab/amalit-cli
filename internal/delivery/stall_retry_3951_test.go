package delivery

// hadron-cli#3951: the same process in all three listings, the worker's
// standing read again inside the lock before the SENDING record, and a
// lost lock after SENDING marked as unconfirmed.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeStanding struct {
	exempt bool
	err    error
	calls  int
	onCall func()
}

func (f *fakeStanding) StallExempt(context.Context, string) (bool, error) {
	f.calls++
	if f.onCall != nil {
		f.onCall()
	}
	return f.exempt, f.err
}

func (h *harness) verifyStallWith(s StallStanding) (StallResult, error) {
	h.t.Helper()
	return h.d.VerifyStall(context.Background(), StallCheck{AlarmEventID: "alarm-1", Window: stallWindow, Standing: s}, h.r)
}

// The process behind the handle is replaced after the first screen read:
// the one typed into would not be the one verified.
func TestStallProcessReplacedBetweenTheFirstTwoListingsTypesNothing3951(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	reads := 0
	h.orca.onRead = func() {
		reads++
		if reads == 1 {
			terms := append(h.orca.terms[:0:0], h.orca.terms...)
			terms[0].IncarnationID = "pid-new"
			h.orca.terms = terms
		}
	}
	h.wantVerdict(h.verifyStall("alarm-1", false), StallHeldUnknown, false)
	h.wantNoSend()
	h.wantStallRecord(StallHeldUnknown)
	// A final hold: never retried.
	h.wantVerdict(h.verifyStall("alarm-1", false), StallHeldUnknown, true)
}

// The worker is paused after the caller's read: the second read, inside the
// lock, sees it and nothing is typed.
func TestStallWorkerPausedAfterTheFirstStandingReadTypesNothing3951(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	st := &fakeStanding{exempt: true}
	res, err := h.verifyStallWith(st)
	if err != nil {
		t.Fatal(err)
	}
	h.wantVerdict(res, StallSkippedExempt, false)
	h.wantNoSend()
	h.wantStallRecord(StallSkippedExempt)
	if st.calls != 1 {
		t.Fatalf("standing read %d times", st.calls)
	}
}

// An unreadable standing: nothing typed and no record, so the check can be
// tried again.
func TestStallStandingReadFailingTypesNothingAndRecordsNothing3951(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	_, err := h.verifyStallWith(&fakeStanding{err: errors.New("server down")})
	if err == nil {
		t.Fatal("want the read's error")
	}
	if errors.Is(err, ErrStallUnconfirmed) {
		t.Fatalf("nothing was recorded, so it is not unconfirmed: %v", err)
	}
	h.wantNoSend()
	if _, ok, _ := h.d.StallRecords.Get(workerID, "alarm-1"); ok {
		t.Fatal("a record was written")
	}
}

// The read sits after the idle check and before the SENDING record and the
// final screen read and listing: no server call follows them.
func TestStallStandingReadIsBeforeTheSendingRecordAndTheFinalReads3951(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	lists := 0
	h.orca.onList = func() { lists++ }
	st := &fakeStanding{}
	st.onCall = func() {
		if _, ok, _ := h.d.StallRecords.Get(workerID, "alarm-1"); ok {
			t.Error("the standing was read after a record was written")
		}
		if lists != 1 || h.orca.reads["term_j"] != 1 {
			t.Errorf("at the standing read: %d listings, %d screen reads; want 1 and 1", lists, h.orca.reads["term_j"])
		}
	}
	res, err := h.verifyStallWith(st)
	if err != nil {
		t.Fatal(err)
	}
	h.wantVerdict(res, StallWoken, false)
	if st.calls != 1 {
		t.Fatalf("standing read %d times, want once", st.calls)
	}
}

// A worker not stalled is not read for its standing again: the read is
// after the idle check.
func TestStallStandingIsNotReadAgainForARecentlyActiveWorker3951(t *testing.T) {
	h := newHarness(t)
	h.quietFor(time.Minute)
	st := &fakeStanding{}
	res, err := h.verifyStallWith(st)
	if err != nil {
		t.Fatal(err)
	}
	h.wantVerdict(res, StallNotStalled, false)
	if st.calls != 0 {
		t.Fatalf("standing read %d times", st.calls)
	}
}

// A lock lost after SENDING leaves an unconfirmed attempt; before it, there
// is no record and the check may be tried again.
func TestStallLostLockAfterSendingIsUnconfirmed3951(t *testing.T) {
	for name, c := range map[string]struct {
		okAfter     int
		unconfirmed bool
	}{"before the record": {0, false}, "after the re-read": {1, true}} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.quietFor(30 * time.Minute)
			calls := 0
			owner := func() bool { calls++; return calls <= c.okAfter }
			_, err := h.d.verifyStallLocked(context.Background(), StallCheck{AlarmEventID: "alarm-1", Window: stallWindow}, h.r, owner)
			if err == nil || errors.Is(err, ErrStallUnconfirmed) != c.unconfirmed {
				t.Fatalf("err %v, want unconfirmed=%v", err, c.unconfirmed)
			}
		})
	}
}

// A final record that cannot be written after SENDING is unconfirmed, not a
// failure to try again (LOCAL P2 at 57538887).
func TestStallFinalRecordWriteFailingAfterSendingIsUnconfirmed3951(t *testing.T) {
	h := newHarness(t)
	h.quietFor(30 * time.Minute)
	h.orca.onSend = func() {
		// Make the verdict path unwritable: a non-empty directory where the
		// record file goes, so the atomic rename fails.
		p := filepath.Join(h.d.StallRecords.Dir, workerID, wakeRecordName("alarm-1"))
		_ = os.Remove(p)
		if err := os.MkdirAll(filepath.Join(p, "x"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_, err := h.verifyStallWith(nil)
	if err == nil || !errors.Is(err, ErrStallUnconfirmed) {
		t.Fatalf("err %v, want unconfirmed", err)
	}
}
