//go:build linux

package hostpoller

import (
	"context"
	"testing"
)

// hadron-cli#3785: the relaunch under a still-open session carries no grant, so the worker id is the
// only thing that names its worker (the loop fixture is Linux-only, like the relaunch census).
func TestRelaunchTellsTheAgentItsWorker3785(t *testing.T) {
	f := newLoopFixture2060(t)
	for range 2 {
		if err := f.p.Step(context.Background()); err != nil {
			t.Fatal(err)
		}
		f.p.Wait()
	}
	if len(f.launches) != 1 {
		t.Fatalf("launches=%d", len(f.launches))
	}
	env := f.launches[0].Env
	if got, n := envValue(env, "HADRON_LAUNCHED_WORKER"); n != 1 || got != "id-iris" {
		t.Errorf("relaunch env must carry HADRON_LAUNCHED_WORKER=id-iris once, got %q (%d): %q", got, n, env)
	}
	if got, n := envValue(env, "HADRON_LAUNCHED_SERVER"); n != 1 || got != "https://private.invalid" {
		t.Errorf("relaunch env must carry the snapshot's server once, got %q (%d): %q", got, n, env)
	}
}
