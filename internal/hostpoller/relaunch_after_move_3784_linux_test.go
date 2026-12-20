//go:build linux

package hostpoller

import (
	"context"
	"testing"
)

// hadron-cli#3784: after `team host move` unassigns the source, its desired
// state no longer lists the worker. A repair pass there starts no second agent,
// although the worktree and its binding are still on the machine and the session
// is still open, even when the pass had already observed the agent missing once.
func TestSourceRepairPassAfterTheMoveStartsNothing3784(t *testing.T) {
	step := func(f *loopFixture2060, n int) {
		t.Helper()
		for range n {
			if err := f.p.Step(context.Background()); err != nil {
				t.Fatal(err)
			}
			f.p.Wait()
		}
	}
	moved := newLoopFixture2060(t)
	step(moved, 1)
	moved.source.snapshot.Workers = nil
	step(moved, 3)
	if len(moved.launches) != 0 {
		t.Fatalf("the source relaunched a moved worker: %d", len(moved.launches))
	}
	// The same passes with the worker still listed do relaunch it.
	kept := newLoopFixture2060(t)
	step(kept, 4)
	if len(kept.launches) != 1 {
		t.Fatalf("the control launched %d", len(kept.launches))
	}
}
