package team

// hadron-cli#3826: a --config source assigned the target before it stopped its
// agent, so a binding an earlier move left there let the target's repair
// relaunch start a second agent on the same session.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Khan/genqlient/graphql"

	"github.com/hadron-memory/hadron-cli/internal/delivery"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
	"github.com/hadron-memory/hadron-cli/internal/hostrelaunch"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

type moveJournal map[string]hostrelaunch.Record

func (j moveJournal) Load(k string) (hostrelaunch.Record, error) { return j[k], nil }
func (j moveJournal) Save(k string, r hostrelaunch.Record) error { j[k] = r; return nil }

type relaunchedAgent struct{}

func (relaunchedAgent) Reference() string { return "term_m1" }
func (relaunchedAgent) Verify(context.Context, hostrelaunch.Target, hostrelaunch.Observation) error {
	return nil
}
func (relaunchedAgent) Rollback(context.Context) error { return nil }

// targetRepair is a host's repair relaunch over its worktree, m1's unless host
// names the other: the real
// runner, desired-state read and binding reader. Nothing runs on m1 until it
// launches, and only the census and the launch are faked.
type targetRepair struct {
	t        *testing.T
	host     string
	url      string
	tree     string
	journal  moveJournal
	sweep    uint64
	launches int
}

// run is two sweeps, which is what a launch takes.
func (tr *targetRepair) run() {
	host := tr.host
	if host == "" {
		host = "m1"
	}
	hs := &hostServer{client: graphql.NewClient(tr.url, http.DefaultClient), app: "app1", serverURL: tr.url}
	for range 2 {
		tr.sweep++
		r := hostrelaunch.Runner{
			Sweep: tr.sweep, Journal: tr.journal,
			Current: func(ctx context.Context, want hostrelaunch.Target) (hostrelaunch.Desired, error) {
				snap, err := hs.RelaunchSnapshot(ctx, host)
				if err != nil {
					tr.t.Errorf("m1 desired state: %v", err)
					return hostrelaunch.Desired{}, err
				}
				for _, w := range snap.Workers {
					d := want
					d.SessionID = w.SessionID
					return hostrelaunch.Desired{Target: d, SweepMode: snap.SweepMode, State: w.Desired, Reason: w.Reason}, nil
				}
				return hostrelaunch.Desired{}, hostrelaunch.ErrNotDesired
			},
			Binding: func(_ context.Context, tg hostrelaunch.Target) (hostrelaunch.Binding, error) {
				b := delivery.WorktreeBindingIdentity(tg.Worktree)
				return hostrelaunch.Binding{AppID: b.AppID, WorkerID: b.WorkerID, SessionID: b.SessionID, Server: strings.TrimRight(b.Server, "/"), Usable: b.Usable}, nil
			},
			Probe: func(context.Context, hostrelaunch.Target) (hostrelaunch.Observation, error) {
				o := hostrelaunch.Observation{Proven: true}
				if tr.launches > 0 {
					o.PIDs = []int{77}
				}
				return o, nil
			},
			Lock: func(context.Context, hostrelaunch.Target) (func(), error) { return func() {}, nil },
			Prepare: func(context.Context, hostrelaunch.Target) (hostrelaunch.Prepared, error) {
				return hostrelaunch.Prepared{Fingerprint: "p", Launch: func(context.Context) (hostrelaunch.Agent, error) {
					tr.launches++
					return relaunchedAgent{}, nil
				}}, nil
			},
		}
		if _, err := r.Execute(context.Background(), hostrelaunch.Target{AppID: "app1", HostID: host, WorkerID: "wkr1", SessionID: "s1", Server: tr.url, Worktree: tr.tree}); err != nil {
			tr.t.Logf("m1 sweep %d: %v", tr.sweep, err)
		}
	}
}

// leftBinding writes the binding an earlier move off m1 left in its worktree.
func leftBinding(t *testing.T, tree, server string) {
	t.Helper()
	raw := fmt.Sprintf(`{"workerId":"wkr1","sessionId":"s1","appId":"app1","server":%q}`, server)
	if err := os.WriteFile(filepath.Join(tree, ".git", "hadron-team-session.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHostMoveLaunchesNothingOnTargetBeforeStop3826(t *testing.T) {
	for name, c := range map[string]struct {
		stale    bool
		wantExit bool
	}{
		"successful move, stale binding on m1": {stale: true},
		"successful move, no binding on m1":    {},
		"source step fails after the assign":   {stale: true, wantExit: true},
	} {
		t.Run(name, func(t *testing.T) {
			platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}, ignoresHold: c.wantExit, refuseUnassign: c.wantExit}
			srv := platform.serve(t)
			source, target := newMoveMachine(t), newMoveMachine(t)
			source.bind(t)
			if c.stale {
				leftBinding(t, target.tree, srv.URL)
			}
			repair := &targetRepair{t: t, url: srv.URL, tree: target.tree, journal: moveJournal{}}
			procs := seamMove(t, source.tree, stepIdle)
			// The target's poller sweeps while the source agent still runs:
			// just before the stop, and after a run that never got there.
			stop, stops := hostMoveStop, 0
			hostMoveStop = func(ctx context.Context, dir string) error {
				stops++
				repair.run()
				if repair.launches != 0 {
					t.Errorf("m1 launched %d agent(s) before the source agent was stopped", repair.launches)
				}
				return stop(ctx, dir)
			}
			_, err := runMove(t, srv.URL, "--config", source.config, "--yes", "--report-timeout", "5s")
			if (err != nil) != c.wantExit {
				t.Fatalf("source run: %v", err)
			}
			if c.wantExit {
				repair.run()
				if procs.agents != 1 || stops != 0 {
					t.Fatalf("the source agent was not left running: agents=%d stops=%d", procs.agents, stops)
				}
				if repair.launches != 0 {
					t.Errorf("m1 launched %d agent(s) beside the running source agent", repair.launches)
				}
				return
			}
			if stops != 1 {
				t.Fatalf("stops = %d, want 1", stops)
			}
		})
	}
}

// A source run that stopped nothing and could not undo its assignment keeps the
// mark and says how to go on; the same command then finishes the source half,
// and the mark stays for the target run.
func TestHostMoveFailedSourceRunKeepsTheMarkUntilRerun3826(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}, ignoresHold: true, refuseUnassign: true}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	procs := seamMove(t, source.tree, stepIdle)
	_, err := runMove(t, srv.URL, "--config", source.config, "--yes")
	if err == nil || !platform.held || len(procs.stopped) != 0 {
		t.Fatalf("err %v held %v stopped %v", err, platform.held, procs.stopped)
	}
	if !strings.Contains(platform.heldReason, "the target run clears it") {
		t.Errorf("the mark does not say who clears it: %q", platform.heldReason)
	}
	for _, say := range []string{
		"run this again",
		"marked leave-alone",
		"`hadron team host unassign wkr1 --host m1 --app app1 --server " + srv.URL + "`",
		"`hadron team worker leave-alone wkr1 --off --app app1 --server " + srv.URL + "`",
	} {
		if !strings.Contains(err.Error(), say) {
			t.Errorf("the error does not say %q: %v", say, err)
		}
	}
	if unassign, off := strings.Index(err.Error(), "team host unassign"), strings.Index(err.Error(), "leave-alone wkr1 --off"); unassign < 0 || off < unassign {
		t.Errorf("the mark is cleared before the target is unassigned: %v", err)
	}
	platform.mu.Lock()
	platform.ignoresHold, platform.refuseUnassign = false, false
	platform.mu.Unlock()
	if _, err := runMove(t, srv.URL, "--config", source.config, "--yes"); err != nil {
		t.Fatalf("rerun: %v (%s)", err, platform.log())
	}
	if !platform.held || !platform.assigned["orca1"] || len(procs.stopped) != 1 {
		t.Fatalf("after the rerun: held %v assigned %v stopped %v", platform.held, platform.assigned, procs.stopped)
	}
}

func TestHostMoveConfigSourceKeepsAPersonsLeaveAlone3826(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}, held: true, heldReason: "mine"}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	seamMove(t, source.tree, stepIdle)
	if _, err := runMove(t, srv.URL, "--config", source.config, "--yes"); err != nil {
		t.Fatalf("source: %v (%s)", err, platform.log())
	}
	if !platform.held || platform.heldReason != "mine" || strings.Contains(platform.log(), "SetWorkerLeaveAlone") {
		t.Fatalf("held %v reason %q log %s", platform.held, platform.heldReason, platform.log())
	}
}

// Ctrl-C after the assignment and before the stop: the run takes its assignment
// and its mark off again, and leaves the agent running.
func TestHostMoveConfigSourceInterruptedUndoesWhatItDid3826(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	procs := seamMove(t, source.tree, stepIdle)
	owners := hostMoveOwners
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	signalled := false
	hostMoveOwners = func(ctx context.Context, dir string) ([]hostpoller.AgentTerminal, error) {
		if !signalled && strings.Contains(platform.log(), "TeamHostAssignWithProfile") {
			signalled = true
			if err := self.Signal(os.Interrupt); err != nil {
				return nil, err
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return owners(ctx, dir)
	}
	_, err = runMove(t, srv.URL, "--config", source.config, "--yes", "--idle-timeout", "5s")
	if exitcode.FromError(err) != exitcode.Cancelled {
		t.Fatalf("err %v", err)
	}
	if platform.held || platform.assigned["m1"] || !platform.assigned["orca1"] || len(procs.stopped) != 0 {
		t.Fatalf("held %v assigned %v stopped %v", platform.held, platform.assigned, procs.stopped)
	}
}

// Interrupted before anything is held, the run still exits as cancelled.
func TestHostMoveConfigSourceInterruptedBeforeTheHold3826(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	seamMove(t, source.tree, stepBusy)
	asked := make(chan struct{}, 1)
	owners := hostMoveOwners
	hostMoveOwners = func(ctx context.Context, dir string) ([]hostpoller.AgentTerminal, error) {
		select {
		case asked <- struct{}{}:
		default:
		}
		return owners(ctx, dir)
	}
	done := make(chan error, 1)
	go func() {
		_, err := runMove(t, srv.URL, "--config", source.config, "--yes", "--idle-timeout", "5s")
		done <- err
	}()
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatalf("never waited for the agent: %s", platform.log())
	}
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := self.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err = <-done; exitcode.FromError(err) != exitcode.Cancelled || len(platform.writes()) != 0 {
		t.Fatalf("err %v writes %v", err, platform.writes())
	}
}

// The target run clears the mark its receipt's source run set. Any other one,
// set before the move or while it ran, stays, and the run says so.
func TestHostMoveTargetLeavesAnotherMarkAndSaysSo3903(t *testing.T) {
	for name, reason := range map[string]string{
		"a person's":            "mine",
		"another session's":     backHoldReason("orca1", "s9"),
		"another source's":      backHoldReason("m7", "s1"),
		"an older source run's": "held by `team host move` off host orca1 to host m2 for session s1 (hadron-cli#3826); the source run clears it once the agent is stopped",
	} {
		t.Run(name, func(t *testing.T) {
			platform := takeoverPlatform()
			platform.heldReason = reason
			url, target, procs := onTarget(t, platform)
			streams, out, errOut := output.Test()
			if _, err := runMoveWith(t, streams, out, url, "--config", target.config, "--receipt", moveReceipt(), "--yes"); err != nil || len(procs.launched) != 1 {
				t.Fatalf("launched %d, err %v (%s)", len(procs.launched), err, platform.log())
			}
			if !platform.held || platform.heldReason != reason || strings.Contains(platform.log(), "SetWorkerLeaveAlone") {
				t.Errorf("held %v reason %q", platform.held, platform.heldReason)
			}
			if !strings.Contains(errOut.String(), "is not this move's, so it was left") {
				t.Errorf("the run does not say the mark stays: %s", errOut.String())
			}
		})
	}
}
