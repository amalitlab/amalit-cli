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
// only once the target has reported that creation succeeded. One that fails, or
// is not finished in time, stops nothing.
func TestHostMoveCreatesAMissingTreeBeforeTheStop3946(t *testing.T) {
	for _, c := range []struct {
		name     string
		statuses []string
		args     []string
		exit     int
		stops    int
		hang     bool
	}{
		{"created", []string{"ISSUED", "COLLECTED", "SUCCEEDED"}, nil, exitcode.OK, 1, false},
		{"failed", []string{"ISSUED", "FAILED"}, nil, exitcode.Error, 0, false},
		{"not finished in time", []string{"COLLECTED"}, []string{"--timeout", "200ms"}, exitcode.Conflict, 0, false},
		{"the time runs out during a read", nil, []string{"--timeout", "200ms"}, exitcode.Conflict, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			platform := movablePlatform()
			platform.trees, platform.createStatuses, platform.hangCreate = nil, c.statuses, c.hang
			url, source, procs := onSource(t, platform, stepIdle)
			stop := hostMoveStop
			hostMoveStop = func(ctx context.Context, dir string) error {
				platform.mu.Lock()
				said := platform.createSaid
				platform.mu.Unlock()
				if said != "SUCCEEDED" {
					t.Errorf("the source agent was stopped when the creation had answered %q", said)
				}
				return stop(ctx, dir)
			}
			_, err := runMove(t, url, append([]string{"--config", source.config, "--repo", "owner/repo", "--yes"}, c.args...)...)
			if got := exitcode.FromError(err); got != c.exit {
				t.Fatalf("exit %d, want %d: %v (%s)", got, c.exit, err, platform.log())
			}
			if !slices.Contains(platform.writes(), "IssueHostOperation") {
				t.Fatalf("no worktree was asked for: %v", platform.writes())
			}
			if got := len(procs.stoppedDirs()); got != c.stops {
				t.Fatalf("stopped %d, want %d", got, c.stops)
			}
		})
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
	for _, says := range []string{"repo/iris", "is not on this machine", "this step changed nothing", "source agent stopped", "leave-alone", "--repo", "next check-in"} {
		if !strings.Contains(err.Error(), says) {
			t.Errorf("the refusal does not say %q: %v", says, err)
		}
	}
	if got := platform.writes()[writes:]; len(got) != 0 || len(procs.launched) != 0 || !platform.held || !platform.assigned["orca1"] {
		t.Fatalf("wrote %v, launched %d, held %t, assigned %v", got, len(procs.launched), platform.held, platform.assigned)
	}

	// One that cannot be checked may be there: creating it is not the way on.
	if err := os.Symlink(target.tree, target.tree); err == nil {
		_, err := runMove(t, url, "--config", target.config, "--receipt", first, "--yes")
		if exitcode.FromError(err) != exitcode.NotFound || !strings.Contains(err.Error(), "could not be checked") || strings.Contains(err.Error(), "--repo") {
			t.Fatalf("unchecked: exit %d: %v", exitcode.FromError(err), err)
		}
		if got := platform.writes()[writes:]; len(got) != 0 {
			t.Fatalf("wrote %v", got)
		}
		if err := os.Remove(target.tree); err != nil {
			t.Fatal(err)
		}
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

// The same on a target that takes its workers from the platform: a worktree
// Orca lists that cannot be checked may be there, and one that is gone is not
// on this machine (blind delta N3).
func TestHostMovePlatformTargetTellsUncheckedFromMissing3946(t *testing.T) {
	w := newToPlatformWorld(t, false)
	receipt := filepath.Join(t.TempDir(), "r.json")
	if _, err := w.run(w.sourceArgs("--repo", "owner/repo", "--receipt-out", receipt, "--yes")...); err != nil {
		t.Fatalf("source: %v (%s)", err, w.platform.log())
	}
	w.procs.setAgents(0)
	if err := os.RemoveAll(w.target.tree); err != nil {
		t.Fatal(err)
	}
	refused := func(says, not string) {
		t.Helper()
		writes := len(w.platform.writes())
		_, err := w.run("--receipt", receipt, "--yes")
		if exitcode.FromError(err) != exitcode.NotFound || !strings.Contains(err.Error(), says) || strings.Contains(err.Error(), not) {
			t.Fatalf("exit %d, want %q without %q: %v", exitcode.FromError(err), says, not, err)
		}
		if got := w.platform.writes()[writes:]; len(got) != 0 || len(w.procs.launched) != 0 {
			t.Fatalf("wrote %v, launched %d", got, len(w.procs.launched))
		}
	}
	refused("is not on this machine", "could not be checked")
	if err := os.Symlink(w.target.tree, w.target.tree); err != nil {
		t.Skipf("symlinks: %v", err)
	}
	refused("could not be checked", "is not on this machine")
}
