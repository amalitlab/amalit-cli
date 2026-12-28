package delivery

import (
	"testing"
	"time"
)

// cli#3782: a draft hold lasting NoScreenAfter is reported as draft_held. The
// sweep and delivery are separate processes, so the episode lives in a store
// both read; the sweep asks it, delivery writes it.

func draftHeld(at time.Time) Event {
	return Event{Time: at, Worker: "Calvin", WorkerID: "wkr-calvin", Span: "chat:1", Kind: Held, Reason: HoldDraft, Terminal: "term_c"}
}

func feedDraft(s *DraftHolds, t0 time.Time, from, to int) {
	for m := from; m <= to; m++ {
		s.Observe(draftHeld(t0.Add(time.Duration(m) * time.Minute)))
	}
}

func TestDraftHoldsEpisodeIsOpenOnlyAfterTheLimit3782(t *testing.T) {
	dir := t.TempDir()
	w := &DraftHolds{Dir: dir}
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	feedDraft(w, t0, 0, 14)
	r := &DraftHolds{Dir: dir} // the sweep: another process, another value
	if r.Open("wkr-calvin", t0.Add(14*time.Minute)) {
		t.Fatal("open at 14 minutes: a draft held under the limit must read as today")
	}
	feedDraft(w, t0, 15, 20)
	if !r.Open("wkr-calvin", t0.Add(20*time.Minute)) {
		t.Fatal("not open at 20 minutes of draft holds")
	}
	if r.Open("wkr-other", t0.Add(20*time.Minute)) {
		t.Fatal("another worker reads as held")
	}
}

func TestDraftHoldsEndWhenTheDraftClears3782(t *testing.T) {
	for _, ending := range []Event{
		{Kind: Delivered}, {Kind: Reconciled}, {Kind: Deferred},
		{Kind: Held, Reason: HoldScreenUnknown},
	} {
		dir := t.TempDir()
		w := &DraftHolds{Dir: dir}
		t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
		feedDraft(w, t0, 0, 20)
		ending.WorkerID, ending.Time = "wkr-calvin", t0.Add(21*time.Minute)
		w.Observe(ending)
		if (&DraftHolds{Dir: dir}).Open("wkr-calvin", t0.Add(21*time.Minute)) {
			t.Fatalf("still open after %s/%s", ending.Kind, ending.Reason)
		}
	}
}

func TestDraftHoldsGoStaleWhenHoldsStop3782(t *testing.T) {
	dir := t.TempDir()
	w := &DraftHolds{Dir: dir}
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	feedDraft(w, t0, 0, 20)
	// The delivery process died or the batch went away without an event.
	if (&DraftHolds{Dir: dir}).Open("wkr-calvin", t0.Add(20*time.Minute+NoScreenGap+time.Second)) {
		t.Fatal("an episode with no hold for longer than NoScreenGap is still open")
	}
}

func TestDraftHoldsAGapStartsANewClock3782(t *testing.T) {
	dir := t.TempDir()
	w := &DraftHolds{Dir: dir}
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	feedDraft(w, t0, 0, 10)
	feedDraft(w, t0, 30, 40) // 20 minutes of silence in between
	if (&DraftHolds{Dir: dir}).Open("wkr-calvin", t0.Add(40*time.Minute)) {
		t.Fatal("the first run's minutes counted across a gap")
	}
}

func TestDraftHoldsSurviveARestart3782(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	feedDraft(&DraftHolds{Dir: dir}, t0, 0, 10)
	feedDraft(&DraftHolds{Dir: dir}, t0, 11, 16) // a new process continues the episode
	if !(&DraftHolds{Dir: dir}).Open("wkr-calvin", t0.Add(16*time.Minute)) {
		t.Fatal("a restarted delivery lost the episode's start")
	}
}

func TestDraftHeldTrackerFiresOncePerEpisodeForDraftOnly3782(t *testing.T) {
	var fires []NoScreenEpisode
	tr := &NoScreenTracker{Match: func(r string) bool { return r == HoldDraft }, Fire: func(e NoScreenEpisode) error { fires = append(fires, e); return nil }}
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	for m := 0; m < 14; m++ {
		tr.Observe(draftHeld(t0.Add(time.Duration(m) * time.Minute)))
	}
	if len(fires) != 0 {
		t.Fatalf("fired before the limit: %d", len(fires))
	}
	for m := 14; m <= 40; m++ {
		tr.Observe(draftHeld(t0.Add(time.Duration(m) * time.Minute)))
	}
	if len(fires) != 1 || fires[0].WorkerID != "wkr-calvin" || !fires[0].HeldSince.Equal(t0) {
		t.Fatalf("fires = %+v, want one for wkr-calvin since %v", fires, t0)
	}
	// a screen-unknown hold is not a draft hold: it never starts this tracker's clock
	var other []NoScreenEpisode
	tr2 := &NoScreenTracker{Match: func(r string) bool { return r == HoldDraft }, Fire: func(e NoScreenEpisode) error { other = append(other, e); return nil }}
	for m := 0; m <= 30; m++ {
		e := draftHeld(t0.Add(time.Duration(m) * time.Minute))
		e.Reason = HoldScreenUnknown
		tr2.Observe(e)
	}
	if len(other) != 0 {
		t.Fatalf("screen-unknown holds fired the draft tracker: %+v", other)
	}
}

func TestDraftUnsupportedMemoExpires3782(t *testing.T) {
	d := &DraftHolds{Dir: t.TempDir()}
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	if d.Unsupported(t0) {
		t.Fatal("remembered a refusal that never happened")
	}
	d.MarkUnsupported(t0)
	if !(&DraftHolds{Dir: d.Dir}).Unsupported(t0.Add(DraftUnsupportedFor - time.Minute)) {
		t.Fatal("forgot the refusal inside the hour")
	}
	if (&DraftHolds{Dir: d.Dir}).Unsupported(t0.Add(DraftUnsupportedFor)) {
		t.Fatal("still remembered after the hour: a deploy would never be picked up")
	}
}
