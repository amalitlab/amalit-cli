//go:build linux

package hostpoller

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
)

// amalit-cli#4628 slice 3, gate condition (f): the C5 sweep and a worker.relaunch never launch over each other. Both take
// the launch reservation and then the binding lock, and each tracks its agent before releasing them, so the other's
// guard under the lock sees it live.

// sweepRelaunch4628 is the C5 loop fixture with worker.relaunch declared, and a binding the relaunch matches.
func sweepRelaunch4628(t *testing.T) (*loopFixture2060, *fakeServer) {
	t.Helper()
	f := newLoopFixture2060(t)
	f.p.startCfg.Capabilities = []string{CapabilityRelaunch}
	f.p.SetServer("https://private.invalid")
	f.p.relaunchBinding = func(string) (hostrelaunch.Binding, error) {
		return hostrelaunch.Binding{AppID: "app-id", WorkerID: "id-iris", SessionID: "still-open", Server: "https://private.invalid", Usable: true}, nil
	}
	// The 2060 fixture's launcher and probe share f.agent unguarded: they never ran beside a second launcher. Here the
	// sweep and the relaunch launch concurrently, so both go through one lock.
	var mu sync.Mutex
	f.p.EnableOrcaLaunch(func(_ context.Context, s OrcaLaunchSpec) (Agent, error) {
		mu.Lock()
		defer mu.Unlock()
		f.launches = append(f.launches, s)
		f.agent = &loopAgent2060{done: make(chan struct{})}
		return f.agent, nil
	}, ConfigProfiles{Cfg: f.p.startCfg})
	f.p.relaunch.Probe = func(context.Context, hostrelaunch.Target) (hostrelaunch.Observation, error) {
		mu.Lock()
		defer mu.Unlock()
		o := hostrelaunch.Observation{Proven: true}
		if f.agent != nil {
			select {
			case <-f.agent.done:
			default:
				o.PIDs = []int{77}
			}
		}
		return o, nil
	}
	f.p.relaunch.Verify = func(_ context.Context, a Agent, _ hostrelaunch.Target, o hostrelaunch.Observation) error {
		mu.Lock()
		defer mu.Unlock()
		if a != f.agent || len(o.PIDs) != 1 || o.PIDs[0] != 77 {
			return errors.New("not own process")
		}
		return nil
	}
	return f, f.p.server.(*fakeServer)
}

func sweepOp4628() Operation {
	return Operation{ID: "r1", Type: OpWorkerRelaunch, WorkerID: "id-iris", AppID: "app-id", LaunchGrant: grant4628,
		Args: map[string]any{"workerId": "id-iris", "sessionId": "still-open"}}
}

func stepLoop4628(t *testing.T, f *loopFixture2060) {
	t.Helper()
	if err := f.p.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.p.Wait()
}

func TestSweepAndRelaunchInOneStepLaunchOnce4628(t *testing.T) {
	// The first step records the absence; in the second the sweep would launch and the relaunch is delivered: they
	// run concurrently, and exactly one agent is launched.
	for i := 0; i < 20; i++ {
		f, srv := sweepRelaunch4628(t)
		stepLoop4628(t, f)
		srv.batches = [][]Operation{{sweepOp4628()}}
		srv.notDone["r1"] = 99
		f.p.BindPoll = 0
		stepLoop4628(t, f)
		if len(f.launches) != 1 {
			t.Fatalf("run %d: launches = %d, want exactly one", i, len(f.launches))
		}
		for _, r := range srv.finalReports() {
			if r.outcome == Failed && !strings.HasPrefix(r.reason, RelaunchAgentLive+": ") && !strings.HasPrefix(r.reason, RelaunchLaunchBusy+": ") && r.reason != relaunchReason(RelaunchNotRedeemed) {
				t.Fatalf("run %d: the relaunch lost the race with an unexpected reason: %+v", i, r)
			}
		}
	}
}

func TestSweepDoesNotRelaunchOverARelaunchedAgent4628(t *testing.T) {
	f, srv := sweepRelaunch4628(t)
	srv.batches = [][]Operation{{sweepOp4628()}}
	srv.notDone["r1"] = 1 // the first ask; the next one says redeemed
	// The sweep's first step records no absence: the relaunch above is collected and launched first or concurrently.
	stepLoop4628(t, f)
	stepLoop4628(t, f)
	stepLoop4628(t, f)
	if len(f.launches) != 1 {
		t.Fatalf("launches = %d: the sweep launched over the relaunched agent", len(f.launches))
	}
	if r := only(t, srv); r.outcome != Succeeded {
		t.Fatalf("report = %+v", r)
	}
	if f.p.agentSessions["id-iris"] != "still-open" {
		t.Fatal("the relaunched agent is not tracked under its session, so the sweep's probe cannot see it")
	}
}

func TestSweepHoldingTheWorktreeMakesTheRelaunchBusy4628(t *testing.T) {
	f, srv := sweepRelaunch4628(t)
	stepLoop4628(t, f) // register
	// The sweep's Lock, as relaunchRunner builds it: the reservation, then the binding lock.
	release, err := f.p.reserveWorktreeLaunch("repo/iris")
	if err != nil {
		t.Fatal(err)
	}
	srv.notDone["r1"] = 1
	f.p.workerRelaunch(context.Background(), sweepOp4628())
	release()
	if r := only(t, srv); r.outcome != Failed || !strings.HasPrefix(r.reason, RelaunchLaunchBusy+": ") {
		t.Fatalf("report = %+v", r)
	}
	if len(f.launches) != 0 {
		t.Fatal("a relaunch launched while the sweep held the worktree")
	}
}

// Victor's FIT change 1: to replace a live agent, mark the worker leave-alone, end the agent, relaunch. The sweep then
// starts nothing in the gap, and the relaunch goes through.
func TestLeaveAloneLetsARelaunchReplaceAnEndedAgent4628(t *testing.T) {
	f, srv := sweepRelaunch4628(t)
	f.source.snapshot.Workers[0].Desired, f.source.snapshot.Workers[0].Reason = "RUNNING", "LEAVE_ALONE"
	stepLoop4628(t, f)
	stepLoop4628(t, f)
	stepLoop4628(t, f)
	if len(f.launches) != 0 {
		t.Fatalf("the sweep started a worker marked leave-alone: %d", len(f.launches))
	}
	srv.batches = [][]Operation{{sweepOp4628()}}
	srv.notDone["r1"] = 1
	stepLoop4628(t, f)
	if len(f.launches) != 1 {
		t.Fatalf("launches = %d, want the relaunch's one", len(f.launches))
	}
	if r := only(t, srv); r.outcome != Succeeded {
		t.Fatalf("report = %+v", r)
	}
	if v, ok := envValue4628(f.launches[0].Env, relaunchGrantEnvVar); !ok || v != grant4628 {
		t.Fatal("the launch was not the relaunch's")
	}
}
