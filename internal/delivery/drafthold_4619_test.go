package delivery

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cli#4619: the draft-hold store's polish: a write failure is one event, the
// store is pruned, one snapshot serves a sweep, and the memo is written whole.

var t4619 = time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)

func TestDraftHoldsWriteFailureIsOneEventUntilItWorksAgain4619(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state") // does not exist: every write fails
	var got []error
	s := &DraftHolds{Dir: dir, OnWriteError: func(err error) { got = append(got, err) }}
	feedDraft(s, t4619, 0, 5)
	if len(got) != 1 {
		t.Fatalf("%d events for a store that stays unwritable, want 1", len(got))
	}
	if !strings.Contains(got[0].Error(), dir) {
		t.Fatalf("the event does not name the path: %v", got[0])
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s.Observe(draftHeld(t4619.Add(20 * time.Minute))) // new episode: a write, which now works
	if len(got) != 1 {
		t.Fatalf("an event for a write that succeeded: %v", got)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	s.Observe(Event{Time: t4619.Add(21 * time.Minute), Worker: "Calvin", WorkerID: "wkr-calvin", Kind: Delivered})
	if len(got) != 2 {
		t.Fatalf("%d events after a second failure following a success, want 2", len(got))
	}
}

func TestDraftHoldsNoDraftTextReachesTheStoreOrTheEvent4619(t *testing.T) {
	dir := t.TempDir()
	var logged []string
	s := &DraftHolds{Dir: dir, OnWriteError: func(err error) { logged = append(logged, err.Error()) }}
	e := draftHeld(t4619)
	e.Span, e.Reason = "chat:SECRET-DRAFT-TEXT", HoldDraft
	e.ResolvedBy = "SECRET-DRAFT-TEXT"
	s.Observe(e)
	raw, err := os.ReadFile(filepath.Join(dir, draftHoldsFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SECRET") {
		t.Fatalf("the store holds event text: %s", raw)
	}
	bad := &DraftHolds{Dir: filepath.Join(dir, "missing"), OnWriteError: func(err error) { logged = append(logged, err.Error()) }}
	bad.Observe(e)
	if len(logged) != 1 || strings.Contains(logged[0], "SECRET") {
		t.Fatalf("the write-failure event carries event text: %v", logged)
	}
}

func TestDraftHoldsPruneRemovedWorkersAndOnlyOurTempFiles4619(t *testing.T) {
	dir := t.TempDir()
	w := &DraftHolds{Dir: dir}
	w.Observe(Event{Time: t4619, Worker: "Gone", WorkerID: "w-gone", Kind: Held, Reason: HoldDraft})
	w.Observe(Event{Time: t4619, Worker: "Kept", WorkerID: "w-kept", Kind: Held, Reason: HoldDraft})
	old := t4619.Add(-time.Hour)
	mk := func(name string, mod time.Time) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
		return p
	}
	leftover := mk("draft-holds.json.123456", old)
	leftoverMemo := mk("draft-held-unsupported.987", old)
	fresh := mk("draft-holds.json.777", t4619) // a write in flight
	unrelated := []string{mk("draft-holds.json.bak", old), mk("draft-holds.json", old), mk("notes.txt", old), mk("other-draft-holds.json.1", old)}
	// the unrelated draft-holds.json above overwrote the store: put the episodes back
	w2 := &DraftHolds{Dir: dir, Registered: func(n string) bool { return n == "Kept" }}
	w2.eps = map[string]draftEpisode{
		"w-gone": {Since: t4619, LastHeld: t4619, Worker: "Gone"},
		"w-kept": {Since: t4619, LastHeld: t4619, Worker: "Kept"},
		"w-old":  {Since: old.Add(-48 * time.Hour), LastHeld: old.Add(-48 * time.Hour), Worker: "Kept"},
	}
	w2.loaded = true
	if err := w2.write(); err != nil {
		t.Fatal(err)
	}
	for _, p := range unrelated[2:] {
		mk(filepath.Base(p), old)
	}
	w2.Observe(Event{Time: t4619.Add(time.Minute), Worker: "Kept", WorkerID: "w-kept", Kind: Held, Reason: HoldDraft})
	eps, err := (&DraftHolds{Dir: dir}).read()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := eps["w-gone"]; ok {
		t.Fatal("the removed worker's episode was kept")
	}
	if _, ok := eps["w-old"]; ok {
		t.Fatal("a day-old episode was kept")
	}
	if _, ok := eps["w-kept"]; !ok {
		t.Fatal("a registered worker's episode was pruned")
	}
	for _, p := range []string{leftover, leftoverMemo} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("leftover %s was not removed (%v)", p, err)
		}
	}
	for _, p := range append([]string{fresh}, unrelated[2:]...) {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("a file this store did not leave behind was touched: %s (%v)", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "draft-holds.json.bak")); err != nil {
		t.Fatalf("a look-alike file was removed: %v", err)
	}
}

func TestDraftHoldsSnapshotReadsOnce4619(t *testing.T) {
	dir := t.TempDir()
	w := &DraftHolds{Dir: dir}
	feedDraft(w, t4619, 0, 20)
	w.MarkUnsupported(t4619.Add(20 * time.Minute))
	v := (&DraftHolds{Dir: dir}).Snapshot(t4619.Add(20 * time.Minute))
	for _, n := range []string{draftHoldsFile, draftUnsupportedFile} {
		if err := os.Remove(filepath.Join(dir, n)); err != nil {
			t.Fatal(err)
		}
	}
	if !v.Open("wkr-calvin") || !v.Unsupported() || v.Open("wkr-other") {
		t.Fatal("the snapshot re-reads the files instead of holding what it read")
	}
	if (*DraftView)(nil).Open("x") || (*DraftView)(nil).Unsupported() {
		t.Fatal("a nil view is not empty")
	}
}

func TestMarkUnsupportedWritesWholeAndLeavesNoTemp4619(t *testing.T) {
	dir := t.TempDir()
	d := &DraftHolds{Dir: dir}
	d.MarkUnsupported(t4619)
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != draftUnsupportedFile {
		t.Fatalf("the directory holds %v, want only the memo", ents)
	}
	if fi, _ := ents[0].Info(); fi.Mode().Perm() != 0o600 {
		t.Fatalf("memo mode %v", fi.Mode().Perm())
	}
}

func TestMarkUnsupportedInterruptedWriteLeavesTheOldMemo4619(t *testing.T) {
	dir := t.TempDir()
	if os.Geteuid() == 0 {
		t.Skip("root writes to a 0500 directory")
	}
	d := &DraftHolds{Dir: dir}
	d.MarkUnsupported(t4619)
	// A read-only directory makes the temp file's creation fail; the old memo stays.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	d.MarkUnsupported(t4619.Add(30 * time.Minute))
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if !d.Unsupported(t4619.Add(time.Minute)) || d.Unsupported(t4619.Add(61*time.Minute)) {
		t.Fatal("the failed write replaced the old memo")
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Fatalf("a temp file was left: %v", ents)
	}
}

// The rename step failing, after the temp file was written: the target is a
// directory. The temp file must not be left behind.
func TestMarkUnsupportedRenameFailureLeavesNoTemp4619(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, draftUnsupportedFile), 0o700); err != nil {
		t.Fatal(err)
	}
	(&DraftHolds{Dir: dir}).MarkUnsupported(t4619)
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != draftUnsupportedFile {
		t.Fatalf("a temp file was left after the failed rename: %v", ents)
	}
}
