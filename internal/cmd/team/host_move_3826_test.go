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

	"github.com/Khan/genqlient/graphql"

	"github.com/hadron-memory/hadron-cli/internal/delivery"
	"github.com/hadron-memory/hadron-cli/internal/hostrelaunch"
)

type moveJournal map[string]hostrelaunch.Record

func (j moveJournal) Load(k string) (hostrelaunch.Record, error)  { return j[k], nil }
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
