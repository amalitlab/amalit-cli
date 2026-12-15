package team

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// hadron-cli#3946: without --repo, a target worktree that is missing, or whose
// presence cannot be known because the target does not have the worker yet, is
// refused before the first write. The refusal names it and the way on.
func TestHostMoveWithoutARepoRefusesAMissingTreeBeforeAnyWrite3946(t *testing.T) {
	check := func(t *testing.T, p *movePlatform, procs *moveProcs, err error) {
		t.Helper()
		if exitcode.FromError(err) != exitcode.Usage {
			t.Fatalf("exit %d: %v", exitcode.FromError(err), err)
		}
		for _, says := range []string{"repo/iris", "m1", "--repo", "nothing was changed"} {
			if !strings.Contains(err.Error(), says) {
				t.Errorf("the refusal does not say %q: %v", says, err)
			}
		}
		if len(p.writes()) != 0 || len(procs.stoppedDirs()) != 0 {
			t.Fatalf("wrote %v, stopped %v", p.writes(), procs.stoppedDirs())
		}
	}
	t.Run("registered without the worktree", func(t *testing.T) {
		platform := movablePlatform()
		platform.trees = nil
		url, source, procs := onSource(t, platform, stepIdle)
		_, err := runMove(t, url, "--config", source.config, "--yes")
		check(t, platform, procs, err)
	})
	for name, joined := range map[string]bool{"--config source": false, "joined source": true} {
		t.Run("the target does not have the worker, "+name, func(t *testing.T) {
			w := newToPlatformWorld(t, joined)
			_, err := w.run(w.sourceArgs("--yes")...)
			check(t, w.platform, w.procs, err)
		})
	}
}

// With --repo the missing worktree is created, and the source agent is stopped
// only once the target has reported it created.
func TestHostMoveCreatesAMissingTreeBeforeTheStop3946(t *testing.T) {
	platform := movablePlatform()
	platform.trees = nil
	url, source, procs := onSource(t, platform, stepIdle)
	stop := hostMoveStop
	hostMoveStop = func(ctx context.Context, dir string) error {
		platform.mu.Lock()
		issued := slices.Index(platform.ops, "IssueHostOperation")
		created := issued >= 0 && slices.ContainsFunc(platform.ops[issued:], func(op string) bool { return strings.HasPrefix(op, "HostOperations") })
		platform.mu.Unlock()
		if !created {
			t.Error("the source agent was stopped before the target reported the worktree created")
		}
		return stop(ctx, dir)
	}
	if _, err := runMove(t, url, "--config", source.config, "--repo", "owner/repo", "--yes"); err != nil {
		t.Fatalf("source: %v (%s)", err, platform.log())
	}
	if len(procs.stoppedDirs()) != 1 {
		t.Fatalf("stopped %v", procs.stoppedDirs())
	}
}

// A worktree the target already has is used as it is: --repo creates nothing.
func TestHostMoveWithARepoKeepsAnExistingTree3946(t *testing.T) {
	w := newToPlatformWorld(t, false)
	w.platform.trees = []string{"repo/iris"}
	if _, err := w.run(w.sourceArgs("--repo", "owner/repo", "--yes")...); err != nil {
		t.Fatalf("source: %v (%s)", err, w.platform.log())
	}
	if slices.Contains(w.platform.writes(), "IssueHostOperation") {
		t.Fatalf("asked for a worktree that is there: %v", w.platform.writes())
	}
}

// A registration can be one check-in old. The target run looks at the disk
// itself and refuses with nothing changed; the source run repeated with --repo
// after the next check-in creates the worktree, and the move completes.
func TestHostMoveStaleRegistrationLeavesASafeRetry3946(t *testing.T) {
	platform := movablePlatform()
	url, source, procs := onSource(t, platform, stepIdle)
	first := filepath.Join(t.TempDir(), "r.json")
	if _, err := runMove(t, url, "--config", source.config, "--repo", "owner/repo", "--receipt-out", first, "--yes"); err != nil {
		t.Fatalf("source: %v (%s)", err, platform.log())
	}
	procs.setAgents(0)

	target := newMoveMachine(t)
	target.registered(t, "m1")
	away := target.tree + "-away"
	if err := os.Rename(target.tree, away); err != nil {
		t.Fatal(err)
	}
	procs = seamMove(t, target.tree, stepIdle)
	procs.agents = 0
	procs.bindAs = func() { target.bind(t) }
	writes := len(platform.writes())
	_, err := runMove(t, url, "--config", target.config, "--receipt", first, "--yes")
	if exitcode.FromError(err) != exitcode.NotFound {
		t.Fatalf("exit %d: %v", exitcode.FromError(err), err)
	}
	for _, says := range []string{"repo/iris", "nothing was changed", "--repo", "next check-in"} {
		if !strings.Contains(err.Error(), says) {
			t.Errorf("the refusal does not say %q: %v", says, err)
		}
	}
	if got := platform.writes()[writes:]; len(got) != 0 || len(procs.launched) != 0 || !platform.held || !platform.assigned["orca1"] {
		t.Fatalf("wrote %v, launched %d, held %t, assigned %v", got, len(procs.launched), platform.held, platform.assigned)
	}

	// The target has checked in since: its registration leaves the tree out.
	platform.mu.Lock()
	platform.trees = nil
	platform.mu.Unlock()
	procs = seamMove(t, source.tree, stepIdle)
	procs.agents = 0
	second := filepath.Join(t.TempDir(), "r.json")
	if _, err := runMove(t, url, "--config", source.config, "--repo", "owner/repo", "--receipt-out", second, "--yes"); err != nil {
		t.Fatalf("source again: %v (%s)", err, platform.log())
	}
	if got := platform.writes()[writes:]; !slices.Equal(got, []string{"IssueHostOperation"}) {
		t.Fatalf("the repeat must only create the worktree: %v", got)
	}
	if err := os.Rename(away, target.tree); err != nil { // the target's poller created it
		t.Fatal(err)
	}
	procs = seamMove(t, target.tree, stepIdle)
	procs.agents = 0
	procs.bindAs = func() { target.bind(t) }
	if _, err := runMove(t, url, "--config", target.config, "--receipt", second, "--yes"); err != nil {
		t.Fatalf("target: %v (%s)", err, platform.log())
	}
	if len(procs.launched) != 1 || platform.held || platform.assigned["orca1"] {
		t.Fatalf("launched %d, held %t, assigned %v", len(procs.launched), platform.held, platform.assigned)
	}
}
