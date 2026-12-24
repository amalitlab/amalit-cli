//go:build linux

package hostpoller

import (
	"context"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
)

// cli#4425: a relaunch skipped for a STATIC mismatch between the platform's desired row and this host's config says
// which one, in its own local code, instead of folding into RELAUNCH_UNPROVEN_WORKTREE (a transient missing proof).

func mismatchLines4425(f *loopFixture2060) *[]string {
	lines := &[]string{}
	f.p.emit = func(e Event) {
		if e.Kind == "relaunch-unproven" || e.Kind == "relaunch-mismatch" {
			wantKind := "relaunch-mismatch"
			if strings.HasPrefix(e.Detail, "RELAUNCH_UNPROVEN") {
				wantKind = "relaunch-unproven"
			}
			if e.Kind != wantKind {
				panic("event kind " + e.Kind + " for " + e.Detail)
			}
			*lines = append(*lines, e.WorkerID+" "+e.Detail)
		}
	}
	return lines
}

func skipOf4425(t *testing.T, f *loopFixture2060, row RelaunchWorker) string {
	t.Helper()
	_, _, skip, ok := f.p.relaunchRunner(f.p.relaunch, f.source.snapshot, row, f.journal, 1, nil)
	if ok {
		t.Fatalf("row %+v was actionable, want a skip", row)
	}
	return skip
}

func TestEachStaticMismatchHasItsOwnSkipCode4425(t *testing.T) {
	cases := []struct {
		name string
		edit func(*RelaunchWorker)
		want string
	}{
		{"family", func(r *RelaunchWorker) { r.Family = "codex" }, "FAMILY_MISMATCH"},
		{"worktree not in the config", func(r *RelaunchWorker) { r.Worktrees = []string{"repo/elsewhere"} }, "WORKTREE_MISMATCH"},
		{"worker not in the config", func(r *RelaunchWorker) { r.WorkerID = "id-ghost" }, "NOT_CONFIGURED"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newLoopFixture2060(t)
			passes3783(t, f, 1) // registers: the poller now knows id-iris
			row := f.source.snapshot.Workers[0]
			c.edit(&row)
			if got := skipOf4425(t, f, row); got != c.want {
				t.Fatalf("skip = %q, want %q", got, c.want)
			}
		})
	}
}

// A real resolution failure (the config names the tree, the directory is not there) is still an unproven worktree.
func TestAResolutionFailureStaysUnproven4425(t *testing.T) {
	f := newLoopFixture2060(t)
	passes3783(t, f, 1)
	row := f.source.snapshot.Workers[0]
	row.Worktrees = []string{"repo/iris", "repo/other"} // not exactly one
	if got := skipOf4425(t, f, row); got != hostrelaunch.UnprovenWorktree {
		t.Fatalf("skip = %q, want %q", got, hostrelaunch.UnprovenWorktree)
	}
}

// The new codes are local and distinct from the existing refusals: none of them is a RELAUNCH_UNPROVEN_* code, so
// the Runner's refusal handling and the worker report never see them, and NOT_CONFIGURED is not "no launcher profile".
func TestSkipCodesAreLocalAndDistinct4425(t *testing.T) {
	codes := []string{hostrelaunch.FamilyMismatch, hostrelaunch.WorktreeMismatch, hostrelaunch.NotConfigured}
	seen := map[string]bool{}
	for _, c := range codes {
		if strings.HasPrefix(c, hostrelaunch.Unproven) || seen[c] || boundedSweepCode(c) != c {
			t.Errorf("code %q must be distinct, not RELAUNCH_UNPROVEN_*, and a valid sweep code", c)
		}
		seen[c] = true
	}
	if seen["NO_LAUNCHER_PROFILE"] {
		t.Error("NOT_CONFIGURED must stay distinct from no launcher profile")
	}
}

// Once per episode per code (cli#3783): a standing mismatch is said once; a change of code is news again.
func TestAMismatchIsSaidOncePerEpisodePerCode4425(t *testing.T) {
	f := newLoopFixture2060(t)
	lines := mismatchLines4425(f)
	f.source.snapshot.Workers[0].Family = "codex"
	passes3783(t, f, 4)
	wantLines3783(t, *lines, "id-iris FAMILY_MISMATCH")
	f.source.snapshot.Workers[0].Family = "claude"
	f.source.snapshot.Workers[0].Worktrees = []string{"repo/elsewhere"}
	passes3783(t, f, 3)
	wantLines3783(t, *lines, "id-iris FAMILY_MISMATCH", "id-iris WORKTREE_MISMATCH")
}

// A mismatched row stays non-actionable for relaunch: nothing is launched however many passes run.
func TestAMismatchedRowIsNeverLaunched4425(t *testing.T) {
	f := newLoopFixture2060(t)
	f.source.snapshot.Workers[0].Family = "codex"
	passes3783(t, f, 4)
	if len(f.launches) != 0 {
		t.Fatalf("launches = %d for a family-mismatched row", len(f.launches))
	}
}

func TestMismatchesAreListedByTheHostCheck4425(t *testing.T) {
	f := newLoopFixture2060(t)
	passes3783(t, f, 1)
	list := func(rows ...RelaunchWorker) []RelaunchMismatch {
		snap := f.source.snapshot
		snap.Workers = rows
		return RelaunchMismatches(f.p.config(), f.p.state, f.p.workerRefs, snap)
	}
	got := list(
		RelaunchWorker{WorkerID: "id-iris", Family: "codex", Desired: "RUNNING", Worktrees: []string{"repo/iris"}},
		RelaunchWorker{WorkerID: "id-ghost", Family: "claude", Desired: "STOPPED", Worktrees: []string{"repo/iris"}},
	)
	if len(got) != 2 || got[0].Code != "FAMILY_MISMATCH" || got[0].Ref != "iris" || got[1].Code != "NOT_CONFIGURED" || got[1].Desired != "STOPPED" {
		t.Fatalf("mismatches = %+v", got)
	}
	got = list(RelaunchWorker{WorkerID: "id-iris", Family: "claude", Desired: "RUNNING", Worktrees: []string{"repo/x"}})
	if len(got) != 1 || got[0].Code != "WORKTREE_MISMATCH" {
		t.Fatalf("mismatches = %+v", got)
	}
	if got = list(RelaunchWorker{WorkerID: "id-iris", Family: "claude", Desired: "RUNNING", Worktrees: []string{"repo/iris"}}); len(got) != 0 {
		t.Fatalf("a matching row was listed: %+v", got)
	}
}

// The agentless end reads the same row the same way: a mismatched row is named, never ended.
func TestAgentlessEndNamesAMismatchAndEndsNothing4425(t *testing.T) {
	f := newLoopFixture2060(t)
	passes3783(t, f, 1)
	row := f.source.snapshot.Workers[0]
	row.Family = "codex"
	outcome, code := f.p.sweepAgentlessEnd(context.Background(), f.p.relaunch, f.source.snapshot, row)
	if outcome != "SKIPPED" || code != hostrelaunch.FamilyMismatch {
		t.Fatalf("agentless end = %s %s, want SKIPPED FAMILY_MISMATCH", outcome, code)
	}
}

// An identity not yet read (no registration answer) is unproven, not a definite NOT_CONFIGURED.
func TestAnUnreadIdentityIsNotNotConfigured4425(t *testing.T) {
	f := newLoopFixture2060(t) // no Step yet: nothing registered, workerRefs empty
	row := f.source.snapshot.Workers[0]
	if got := skipOf4425(t, f, row); got != hostrelaunch.UnprovenWorktree {
		t.Fatalf("skip before any registration = %q, want %q", got, hostrelaunch.UnprovenWorktree)
	}
	passes3783(t, f, 1) // registered: an id the answer does not know is now a definite NOT_CONFIGURED
	row.WorkerID = "id-ghost"
	if got := skipOf4425(t, f, row); got != hostrelaunch.NotConfigured {
		t.Fatalf("skip after registration = %q, want %q", got, hostrelaunch.NotConfigured)
	}
}

// Each arm of a resolution failure stays unproven, not a mismatch: an invalid token, and a configured tree that has
// no directory (the containedWorktree failure).
func TestEveryResolutionFailureArmStaysUnproven4425(t *testing.T) {
	f := newLoopFixture2060(t)
	passes3783(t, f, 1)
	c := f.p.config()
	w := c.Workers["iris"]
	w.Worktrees = append(append([]string{}, w.Worktrees...), "repo/gone") // configured, never created on disk
	c.Workers["iris"] = w
	for name, trees := range map[string][]string{"invalid token": {"../escape"}, "configured tree with no directory": {"repo/gone"}, "no trees": {}} {
		row := f.source.snapshot.Workers[0]
		row.Worktrees = trees
		if got := skipOf4425(t, f, row); got != hostrelaunch.UnprovenWorktree {
			t.Errorf("%s: skip = %q, want %q", name, got, hostrelaunch.UnprovenWorktree)
		}
	}
}
