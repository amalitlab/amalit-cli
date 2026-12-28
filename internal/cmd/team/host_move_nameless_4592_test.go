package team

import (
	"os"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4592 item 7: a nameless worker's displayName is its URN, which is no git
// ref, so a move that must create a worktree has no default branch for it.
// That is known before the first write, so the move refuses then (asking for
// --branch) rather than at the creation step, after the target was assigned.
// byID keys the source host's config entry by the worker's id, the only
// spelling a nameless worker has (its name is its URN).
func byID4592(t *testing.T, config string) {
	t.Helper()
	b, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(b), "  Iris:", "  wkr1:", 1)
	if edited == string(b) {
		t.Fatal("the host.yaml edit matched nothing: the fixture changed shape")
	}
	if err := os.WriteFile(config, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHostMoveOfANamelessWorkerRefusesBeforeAnyWriteWithoutABranch4592(t *testing.T) {
	check := func(t *testing.T, p *movePlatform, procs *moveProcs, err error) {
		t.Helper()
		if got := exitcode.FromError(err); got != exitcode.Usage {
			t.Fatalf("exit %d, want Usage: %v", got, err)
		}
		for _, says := range []string{"--branch", "nameless", "nothing was changed"} {
			if !strings.Contains(err.Error(), says) {
				t.Errorf("the refusal does not say %q: %v", says, err)
			}
		}
		if len(p.writes()) != 0 || len(procs.stoppedDirs()) != 0 {
			t.Fatalf("wrote %v, stopped %v: the refusal came after a write", p.writes(), procs.stoppedDirs())
		}
	}
	t.Run("the target registers the worker without the worktree", func(t *testing.T) {
		platform := movablePlatform()
		platform.nameless, platform.trees = true, nil
		url, source, procs := onSource(t, platform, stepIdle)
		byID4592(t, source.config)
		_, err := runMove(t, url, "--config", source.config, "--repo", "owner/repo", "--yes")
		check(t, platform, procs, err)
	})
	for name, joined := range map[string]bool{"--config source": false, "joined source": true} {
		t.Run("the target does not have the worker yet, "+name, func(t *testing.T) {
			w := newToPlatformWorld(t, joined)
			w.platform.nameless = true
			if !joined {
				byID4592(t, w.source.config)
			}
			_, err := w.run(w.sourceArgs("--repo", "owner/repo", "--yes")...)
			check(t, w.platform, w.procs, err)
		})
	}
}

// Naming the branch is the way on, and a nameless worker whose target already
// has the worktree needs no branch at all.
func TestHostMoveOfANamelessWorkerWithABranchOrATreeProceeds4592(t *testing.T) {
	t.Run("--branch given", func(t *testing.T) {
		platform := movablePlatform()
		platform.nameless, platform.trees = true, nil
		platform.createStatuses = []string{"ISSUED", "COLLECTED", "SUCCEEDED"}
		url, source, _ := onSource(t, platform, stepIdle)
		byID4592(t, source.config)
		if _, err := runMove(t, url, "--config", source.config, "--repo", "owner/repo", "--branch", "iris/work", "--yes"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("the target already has the worktree", func(t *testing.T) {
		platform := movablePlatform()
		platform.nameless = true
		url, source, _ := onSource(t, platform, stepIdle)
		byID4592(t, source.config)
		if _, err := runMove(t, url, "--config", source.config, "--yes"); err != nil {
			t.Fatal(err)
		}
	})
}
