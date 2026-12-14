package team

// hadron-cli#3826: a --config source assigned the target before it stopped its
// agent, so a binding an earlier move left there let the target's repair
// relaunch start a second agent on the same session.

import (
	"context"
	"errors"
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

// targetRepair is m1's repair relaunch over the target worktree: the real
// runner, desired-state read and binding reader. Nothing runs on m1 until it
// launches, and only the census and the launch are faked.
type targetRepair struct {
	t        *testing.T
	url      string
	tree     string
	journal  moveJournal
	sweep    uint64
	launches int
}

// run is two sweeps, which is what a launch takes.
func (tr *targetRepair) run() {
	hs := &hostServer{client: graphql.NewClient(tr.url, http.DefaultClient), app: "app1", serverURL: tr.url}
	for range 2 {
		tr.sweep++
		r := hostrelaunch.Runner{
			Sweep: tr.sweep, Journal: tr.journal,
			Current: func(ctx context.Context, want hostrelaunch.Target) (hostrelaunch.Desired, error) {
				snap, err := hs.RelaunchSnapshot(ctx, "m1")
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
		if _, err := r.Execute(context.Background(), hostrelaunch.Target{AppID: "app1", HostID: "m1", WorkerID: "wkr1", SessionID: "s1", Server: tr.url, Worktree: tr.tree}); err != nil {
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
		deaf, stale bool
		wantExit    bool
	}{
		"successful move, stale binding on m1": {stale: true},
		"successful move, no binding on m1":    {},
		"source step fails after the assign":   {deaf: true, stale: true, wantExit: true},
	} {
		t.Run(name, func(t *testing.T) {
			platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}, deafAfterUnassign: c.deaf}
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
			_, err := runMove(t, srv.URL, "--config", source.config, "--yes", "--report-timeout", "50ms")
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

// A source run that fails after the assign keeps the mark and says how to go
// on; the same command then finishes the move and clears it.
func TestHostMoveFailedSourceRunKeepsTheMarkUntilRerun3826(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}, deafAfterUnassign: true}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	procs := seamMove(t, source.tree, stepIdle)
	_, err := runMove(t, srv.URL, "--config", source.config, "--yes", "--report-timeout", "50ms")
	if exitcode.FromError(err) != exitcode.Conflict || !platform.held || len(procs.stopped) != 0 {
		t.Fatalf("err %v held %v stopped %v", err, platform.held, procs.stopped)
	}
	if !strings.Contains(platform.heldReason, "the source run clears it") {
		t.Errorf("the mark does not say who clears it: %q", platform.heldReason)
	}
	for _, say := range []string{
		"run this again with --from-workdir repo/iris",
		"marked leave-alone",
		"`hadron team host unassign wkr1 --host m1 --app app1 --server " + srv.URL + "`",
		"`hadron team worker leave-alone wkr1 --off --app app1 --server " + srv.URL + "`",
		"`hadron team host assign wkr1 --host orca1 --workdir repo/iris --family claude --app app1 --server " + srv.URL + "`",
	} {
		if !strings.Contains(err.Error(), say) {
			t.Errorf("the error does not say %q: %v", say, err)
		}
	}
	// Clearing the mark is the last step of giving up, so a failed assignment
	// leaves the worker held.
	if assign, off := strings.Index(err.Error(), "team host assign"), strings.Index(err.Error(), "leave-alone wkr1 --off"); assign < 0 || off < assign {
		t.Errorf("the mark is cleared before the source is assigned again: %v", err)
	}
	platform.mu.Lock()
	platform.deafAfterUnassign, platform.terminal = false, ""
	platform.mu.Unlock()
	if _, err := runMove(t, srv.URL, "--config", source.config, "--from-workdir", "repo/iris", "--yes"); err != nil {
		t.Fatalf("rerun: %v (%s)", err, platform.log())
	}
	if platform.held || len(procs.stopped) != 1 {
		t.Fatalf("after the rerun: held %v stopped %v", platform.held, procs.stopped)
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

// Ctrl-C no longer just kills a --config source run: it holds the worker, so it
// says what it left.
func TestHostMoveConfigSourceInterruptedSaysWhatItLeft3826(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}, deafAfterUnassign: true}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	procs := seamMove(t, source.tree, stepIdle)
	done := make(chan error, 1)
	go func() {
		_, err := runMove(t, srv.URL, "--config", source.config, "--yes", "--report-timeout", "5s")
		done <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(platform.log(), "TeamHostUnassign"); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no unassign: %s", platform.log())
		}
	}
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := self.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	err = <-done
	if exitcode.FromError(err) != exitcode.Cancelled || !strings.Contains(err.Error(), "marked leave-alone") {
		t.Fatalf("err %v", err)
	}
	if !platform.held || len(procs.stopped) != 0 {
		t.Fatalf("held %v stopped %v", platform.held, procs.stopped)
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

// An unfinished move leaves its target assigned and held. A move of the same
// session to another host is refused before it touches an assignment: with both
// assigned, whoever cleared the mark would free two targets.
func TestHostMoveRefusesWhileAnotherMoveHoldsTheSession3826(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}, others: []string{"m2"}, failUnassigns: 1}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	procs := seamMove(t, source.tree, stepIdle)
	if _, err := runMove(t, srv.URL, "--config", source.config, "--yes"); err == nil || !platform.held || !platform.assigned["m1"] {
		t.Fatalf("the first run was to fail with m1 assigned and held: %v (%s)", err, platform.log())
	}
	hold, before := platform.heldReason, len(platform.writes())
	receiptPath := filepath.Join(t.TempDir(), "r.json")
	_, err := runMove(t, srv.URL, "--config", source.config, "--to", "m2", "--yes", "--receipt-out", receiptPath)
	if exitcode.FromError(err) != exitcode.Conflict {
		t.Fatalf("the second move was not refused: %v (%s)", err, platform.log())
	}
	for _, say := range []string{"to host m1 for session s1", "`hadron team worker leave-alone wkr1 --off"} {
		if !strings.Contains(err.Error(), say) {
			t.Errorf("the refusal does not say %q: %v", say, err)
		}
	}
	if got := platform.writes()[before:]; len(got) != 0 || platform.assigned["m2"] || platform.heldReason != hold || len(procs.stopped) != 0 {
		t.Errorf("writes %v, m2 %v, reason %q, stopped %v", got, platform.assigned["m2"], platform.heldReason, procs.stopped)
	}
	if _, serr := os.Stat(receiptPath); !errors.Is(serr, os.ErrNotExist) {
		t.Errorf("a receipt was written: %v", serr)
	}
	// The same move again takes its own hold up and finishes.
	if _, err := runMove(t, srv.URL, "--config", source.config, "--yes"); err != nil || platform.held {
		t.Fatalf("rerun: %v held %v (%s)", err, platform.held, platform.log())
	}
}

// not take an unfinished move's hold as its own and clear it.
func TestHostMoveKeepsTheHoldOfAMoveToAnotherTarget3826(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}, deafAfterUnassign: true}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	seamMove(t, source.tree, stepIdle)
	if _, err := runMove(t, srv.URL, "--config", source.config, "--yes", "--report-timeout", "50ms"); err == nil {
		t.Fatal("the first run was to fail")
	}
	// The same hold, as an unfinished move to host m2 would have written it.
	platform.mu.Lock()
	other := strings.Replace(platform.heldReason, "to host m1", "to host m2", 1)
	if other == platform.heldReason {
		t.Errorf("the mark does not name the target: %q", other)
	}
	platform.heldReason, platform.deafAfterUnassign, platform.terminal = other, false, ""
	platform.mu.Unlock()
	if _, err := runMove(t, srv.URL, "--config", source.config, "--from-workdir", "repo/iris", "--yes"); err != nil {
		t.Fatalf("source: %v (%s)", err, platform.log())
	}
	if !platform.held || platform.heldReason != other {
		t.Fatalf("the other move's hold was cleared or replaced: held %v reason %q", platform.held, platform.heldReason)
	}
}
