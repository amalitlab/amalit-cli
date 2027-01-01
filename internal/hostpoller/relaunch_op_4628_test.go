//go:build !windows

package hostpoller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// amalit-cli#4628 slice 3: the host carries out worker.relaunch. The design is issue comment 8287330131, the gate's
// conditions (a)-(g) are the CHECKED stamp, comment 8287389831, and Victor's four changes, conditions (h)-(l), are
// comments 8287493767 and 8287536567.

const (
	grant4628   = "rg_planted_relaunch_grant_4628_do_not_leak"
	server4628  = "https://srv.example"
	app4628     = "app-4628"
	session4628 = "sess-4628"
	worker4628  = "id-iris"
)

type relaunchFix4628 struct {
	t      *testing.T
	p      *Poller
	srv    *fakeServer
	host   *fakeHost
	dir    string
	mu     sync.Mutex
	events []Event
}

// plantBinding4628 writes a worktree's session binding the way `team session start` leaves it.
func plantBinding4628(t *testing.T, dir, worker, session, app, server string, mode os.FileMode) {
	t.Helper()
	cache := filepath.Join(dir, ".hadron-team")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(cache, "hadron-team-session.json")
	body := fmt.Sprintf(`{"workerId":%q,"sessionId":%q,"appId":%q,"server":%q}`, worker, session, app, server)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil { // #nosec G306 -- a fixture
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func newRelaunch4628(t *testing.T) *relaunchFix4628 {
	t.Helper()
	p, srv, host := testPoller(t)
	f := &relaunchFix4628{t: t, p: p, srv: srv, host: host}
	p.emit = func(e Event) { f.mu.Lock(); f.events = append(f.events, e); f.mu.Unlock() }
	p.startCfg.Capabilities = []string{CapabilityRelaunch}
	p.SetServer(server4628 + "/")
	p.BindPoll = time.Second
	f.dir = p.startCfg.WorktreePath("repo/iris")
	plantBinding4628(t, f.dir, worker4628, session4628, app4628, server4628, 0o600)
	// A kept credential for this very session: the relaunched agent must not get it (gate decision 3).
	old := loadSessionCredential
	loadSessionCredential = func(string, string, string) (string, bool) { return "kept-old-credential-4628", true }
	t.Cleanup(func() { loadSessionCredential = old })
	// Register, so the worker id resolves.
	step(t, p)
	return f
}

func relaunchOp4628(grant string) Operation {
	return Operation{ID: "r1", Type: OpWorkerRelaunch, WorkerID: worker4628, AppID: app4628, LaunchGrant: grant,
		Args: map[string]any{"workerId": worker4628, "sessionId": session4628}}
}

// deliver collects op in one step, with notDone NOT_DONE answers before the server says it was redeemed.
func (f *relaunchFix4628) deliver(op Operation, notDone int) {
	f.t.Helper()
	f.srv.mu.Lock()
	f.srv.batches = append(f.srv.batches, []Operation{op})
	f.srv.notDone[op.ID] = notDone
	f.srv.mu.Unlock()
	step(f.t, f.p)
}

func (f *relaunchFix4628) launches() []OrcaLaunchSpec {
	f.host.mu.Lock()
	defer f.host.mu.Unlock()
	return append([]OrcaLaunchSpec{}, f.host.launches...)
}

// leaks fails the test when the planted grant appears anywhere but the launch environment: the host's events (its
// log and stdout), every report's reason, the state file, the launch's argv and prompt.
func (f *relaunchFix4628) leaks() {
	f.t.Helper()
	f.mu.Lock()
	evs := fmt.Sprintf("%+v", f.events)
	f.mu.Unlock()
	if strings.Contains(evs, grant4628) {
		f.t.Errorf("the grant is in the host's log: %s", evs)
	}
	for _, r := range f.srv.finalReports() {
		if strings.Contains(fmt.Sprintf("%+v", r), grant4628) {
			f.t.Errorf("the grant is in a report: %+v", r)
		}
	}
	if b, err := os.ReadFile(f.p.startCfg.StateFile); err == nil && strings.Contains(string(b), grant4628) {
		f.t.Errorf("the grant is in the state file")
	}
	for _, s := range f.launches() {
		if strings.Contains(strings.Join(s.Argv, " "), grant4628) || strings.Contains(s.Prompt, grant4628) {
			f.t.Errorf("the grant is on the argv or in the prompt: %+v", s)
		}
	}
}

func envValue4628(env []string, name string) (string, bool) {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok {
			return v, true
		}
	}
	return "", false
}

func TestRelaunchLaunchesWithTheGrantOnlyAndSucceedsOnceRedeemed4628(t *testing.T) {
	f := newRelaunch4628(t)
	f.deliver(relaunchOp4628(grant4628), 2) // the first ask, then one wait
	l := f.launches()
	if len(l) != 1 {
		t.Fatalf("launches = %d, want 1", len(l))
	}
	s := l[0]
	for name, want := range map[string]string{
		relaunchGrantEnvVar:    grant4628,
		sessioncred.EnvHostID:  "h1",
		sessioncred.EnvSession: session4628,
		LaunchedWorkerEnvVar:   worker4628,
		LaunchedServerEnvVar:   server4628,
	} {
		if got, ok := envValue4628(s.Env, name); !ok || got != want {
			t.Errorf("%s = %q (set %v), want %q", name, got, ok, want)
		}
	}
	for _, name := range []string{launchGrantEnvVar, sessioncred.EnvCredential} {
		if _, ok := envValue4628(s.Env, name); ok {
			t.Errorf("the relaunched agent got %s; it must get the relaunch grant only (gate decision 3)", name)
		}
	}
	if s.Dir != f.dir {
		t.Errorf("launched in %q, want the bound worktree %q", s.Dir, f.dir)
	}
	// Gate (b): redeem-relaunch comes first in the prompt, before recover, and the prompt holds no grant.
	ri, ci := strings.Index(s.Prompt, "amalit team session redeem-relaunch"), strings.Index(s.Prompt, "session recover")
	if ri < 0 || ci < 0 || ri > ci || strings.Contains(s.Prompt, "session start") {
		t.Errorf("the prompt must put redeem-relaunch first and never bind: %q", s.Prompt)
	}
	r := only(t, f.srv)
	if r.outcome != Succeeded {
		t.Fatalf("report = %+v, want SUCCEEDED", r)
	}
	if f.host.agent.terminations() != 0 {
		t.Error("a redeemed relaunch's agent was stopped")
	}
	f.p.mu.Lock()
	sess := f.p.agentSessions[worker4628]
	f.p.mu.Unlock()
	if sess != session4628 || !f.p.agentRunningIn("repo/iris") {
		t.Errorf("the relaunched agent is not tracked with its session: %q", sess)
	}
	f.leaks()
}

func TestRelaunchSpecRefusesBothGrants4628(t *testing.T) {
	w := WorkerConfig{DiskTmp: t.TempDir()}
	prof, acct := LauncherProfile{Family: "claude", Mode: ModeLong}, AccountProfile{Bin: "claude"}
	lf := launchedFor{WorkerID: "w", Server: "https://s", HostID: "h", SessionID: "s", RelaunchGrant: "rg"}
	if _, err := orcaProfileLaunchSpec("iris", lf, w, t.TempDir(), "lg", "", prof, acct, Bind{}); !errors.Is(err, errTwoGrants) {
		t.Fatalf("a launch grant and a relaunch grant on one spec must be refused: %v", err)
	}
	lf.HostID = ""
	if _, err := orcaProfileLaunchSpec("iris", lf, w, t.TempDir(), "", "", prof, acct, Bind{}); err == nil {
		t.Fatal("a relaunch grant with no host id beside it must be refused")
	}
}

func TestRelaunchNotDeclaredLaunchesNothing4628(t *testing.T) {
	f := newRelaunch4628(t)
	f.p.startCfg.Capabilities = nil
	f.deliver(relaunchOp4628(grant4628), 1)
	if len(f.launches()) != 0 {
		t.Fatal("an undeclared relaunch launched")
	}
	if r := only(t, f.srv); r.outcome != Failed || !strings.HasPrefix(r.reason, RelaunchNotDeclared+": ") {
		t.Fatalf("report = %+v", r)
	}
}

func TestRelaunchRegistrationCarriesTheCapabilityExactlyWhenDeclared4628(t *testing.T) {
	f := newRelaunch4628(t)
	last := func() []string {
		f.srv.mu.Lock()
		defer f.srv.mu.Unlock()
		return f.srv.regs[len(f.srv.regs)-1].Capabilities
	}
	if got := last(); len(got) != 1 || got[0] != "worker.relaunch" {
		t.Fatalf("declared: capabilities = %q", got)
	}
	f.p.startCfg.Capabilities = nil
	step(t, f.p)
	if got := last(); len(got) != 0 {
		t.Fatalf("not declared: capabilities = %q", got)
	}
}

// Every refusal reports its code and fixed sentence, launches nothing and leaves no reservation held.
func TestRelaunchRefusalsLaunchNothing4628(t *testing.T) {
	cases := []struct {
		name  string
		code  string
		setup func(f *relaunchFix4628, op *Operation)
	}{
		{"worker not configured", RelaunchWorkerNotHere, func(f *relaunchFix4628, op *Operation) {
			op.WorkerID, op.Args["workerId"] = "id-nobody", "id-nobody"
		}},
		{"no binding", RelaunchSessionMismatch, func(f *relaunchFix4628, op *Operation) {
			_ = os.RemoveAll(filepath.Join(f.dir, ".hadron-team"))
		}},
		{"another session", RelaunchSessionMismatch, func(f *relaunchFix4628, op *Operation) { op.Args["sessionId"] = "sess-other" }},
		{"another App", RelaunchSessionMismatch, func(f *relaunchFix4628, op *Operation) { op.AppID = "app-other" }},
		{"another worker's binding", RelaunchSessionMismatch, func(f *relaunchFix4628, op *Operation) {
			plantBinding4628(f.t, f.dir, "id-other", session4628, app4628, server4628, 0o600)
		}},
		{"another server", RelaunchSessionMismatch, func(f *relaunchFix4628, op *Operation) { f.p.SetServer("https://other.example") }},
		{"no server known", RelaunchSessionMismatch, func(f *relaunchFix4628, op *Operation) { f.p.SetServer("") }},
		{"untrusted binding", RelaunchSessionMismatch, func(f *relaunchFix4628, op *Operation) {
			plantBinding4628(f.t, f.dir, worker4628, session4628, app4628, server4628, 0o660)
		}},
		{"two trees bound to the session", RelaunchSessionMismatch, func(f *relaunchFix4628, op *Operation) {
			w := f.p.startCfg.Workers["iris"]
			w.Worktrees = append(w.Worktrees, "repo/iris2")
			f.p.startCfg.Workers["iris"] = w
			plantBinding4628(f.t, f.p.startCfg.WorktreePath("repo/iris2"), worker4628, session4628, app4628, server4628, 0o600)
		}},
		{"worktree gone", RelaunchWorktreeGone, func(f *relaunchFix4628, op *Operation) {
			f.host.mu.Lock()
			delete(f.host.trees, f.dir)
			f.host.mu.Unlock()
		}},
		{"worktree uninspectable", RelaunchWorktreeGone, func(f *relaunchFix4628, op *Operation) {
			f.host.inspectErr = errors.New("untrusted repo config at " + f.dir)
		}},
		{"no launcher profile", RelaunchNoLauncherProfile, func(f *relaunchFix4628, op *Operation) {
			w := f.p.startCfg.Workers["iris"]
			w.Profile = nil
			f.p.startCfg.Workers["iris"] = w
		}},
		{"a profile of another family", RelaunchNoLauncherProfile, func(f *relaunchFix4628, op *Operation) {
			w := f.p.startCfg.Workers["iris"]
			prof := *w.Profile
			prof.Family = "codex"
			w.Profile = &prof
			f.p.startCfg.Workers["iris"] = w
		}},
		{"no grant", RelaunchNoGrant, func(f *relaunchFix4628, op *Operation) { op.LaunchGrant = "" }},
		{"launch reservation held", RelaunchLaunchBusy, func(f *relaunchFix4628, op *Operation) {
			release, err := f.p.reserveWorktreeLaunch("repo/iris")
			if err != nil {
				f.t.Fatal(err)
			}
			f.t.Cleanup(release)
		}},
		{"binding lock held", RelaunchLaunchBusy, func(f *relaunchFix4628, op *Operation) {
			f.p.lockBinding = func(string, time.Duration) (func(), error) { return nil, errors.New("held by pid 4242") }
		}},
		{"move lock held", RelaunchMoveInProgress, func(f *relaunchFix4628, op *Operation) {
			f.p.moveLockHeld = func(string) (bool, error) { return true, nil }
		}},
		{"move lock unreadable", RelaunchMoveLockUnreadable, func(f *relaunchFix4628, op *Operation) {
			f.p.moveLockHeld = func(string) (bool, error) { return false, errors.New("open " + f.dir + "/.lock: permission denied") }
		}},
		{"recorded live agent", RelaunchAgentLive, func(f *relaunchFix4628, op *Operation) {
			f.p.trackAgent(worker4628, "repo/iris", &fakeAgent{done: make(chan struct{})})
		}},
		{"a process in the tree", RelaunchAgentLive, func(f *relaunchFix4628, op *Operation) {
			f.host.occupant = "pid 4242 (claude --dangerously-skip-permissions)"
		}},
		{"occupancy unknown", RelaunchOccupancyUnknown, func(f *relaunchFix4628, op *Operation) {
			f.host.occupantErr = errors.New("reading /proc/4242/cwd: permission denied")
		}},
		{"launch failed, classified", RelaunchLaunchFailed + ": " + hostrelaunch.FailureTerminalCreateRefused, func(f *relaunchFix4628, op *Operation) {
			f.host.launchErr = &hostrelaunch.LaunchError{Code: hostrelaunch.FailureTerminalCreateRefused, Err: errors.New("orca said no at " + f.dir)}
		}},
		{"launch failed, unclassified", RelaunchLaunchFailed + ": " + RelaunchLaunchUnclassified, func(f *relaunchFix4628, op *Operation) {
			f.host.launchErr = errors.New("orca: pid 4242 argv [claude --x] in " + f.dir)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newRelaunch4628(t)
			op := relaunchOp4628(grant4628)
			tc.setup(f, &op)
			f.deliver(op, 1)
			if n := len(f.launches()); n != 0 && !strings.HasPrefix(tc.code, RelaunchLaunchFailed) {
				t.Fatalf("launches = %d, want 0", n)
			}
			r := only(t, f.srv)
			if r.outcome != Failed || !strings.HasPrefix(r.reason, tc.code+": ") {
				t.Fatalf("report = %+v, want FAILED %s", r, tc.code)
			}
			if tc.code == RelaunchAgentLive && !strings.Contains(r.reason, "End it first") {
				t.Errorf("the live-agent refusal must say to end the agent first: %q", r.reason)
			}
			assertPathFree4628(t, r.reason, f.dir)
			if release, err := f.p.reserveWorktreeLaunch("repo/iris"); err != nil && tc.name != "launch reservation held" {
				t.Errorf("a refused relaunch left its reservation held: %v", err)
			} else if err == nil {
				release()
			}
			f.leaks()
		})
	}
}

// Gate condition (a): no reported reason holds a path, a pid, an argument vector or a worktree's name.
var digits4628 = regexp.MustCompile(`[0-9]`)

func assertPathFree4628(t *testing.T, reason, dir string) {
	t.Helper()
	for _, bad := range []string{dir, "repo/iris", "/", "argv", "--", "claude ", "orca:", "[", grant4628} {
		if strings.Contains(reason, bad) {
			t.Errorf("reported reason holds %q: %q", bad, reason)
		}
	}
	if digits4628.MatchString(reason) {
		t.Errorf("reported reason holds a number (a pid?): %q", reason)
	}
}

func TestEveryRelaunchReasonIsFixedAndPathFree4628(t *testing.T) {
	codes := []string{RelaunchNotDeclared, RelaunchDeliveryOnly, RelaunchWorkerNotHere, RelaunchSessionMismatch, RelaunchWorktreeGone,
		RelaunchMoveInProgress, RelaunchMoveLockUnreadable, RelaunchLaunchBusy, RelaunchAgentLive, RelaunchOccupancyUnknown,
		RelaunchNoGrant, RelaunchNoLauncherProfile, RelaunchLaunchFailed, RelaunchNotRedeemed}
	if len(codes) != len(relaunchReasons) {
		t.Fatalf("the table has %d codes, this test %d: keep them one list", len(relaunchReasons), len(codes))
	}
	for _, c := range codes {
		if relaunchReasons[c] == "" {
			t.Errorf("%s has no fixed sentence", c)
		}
		assertPathFree4628(t, relaunchReason(c), "/nowhere")
	}
	for _, sub := range []string{hostrelaunch.FailureSetupFailed, hostrelaunch.FailureVerifyFailed, hostrelaunch.FailureTimeout,
		hostrelaunch.FailureTerminalCreateRefused, hostrelaunch.FailureLaunchExitNonzero} {
		got := relaunchLaunchFailedReason(&hostrelaunch.LaunchError{Code: sub, Err: errors.New("/secret/path pid 4242")})
		if !strings.HasPrefix(got, RelaunchLaunchFailed+": "+sub+": ") {
			t.Errorf("%s: %q", sub, got)
		}
		assertPathFree4628(t, got, "/secret/path")
	}
	if got := relaunchLaunchFailedReason(errors.New("/secret/path pid 4242")); !strings.HasPrefix(got, RelaunchLaunchFailed+": "+RelaunchLaunchUnclassified+": ") {
		t.Errorf("unclassified: %q", got)
	}
}

func TestRelaunchOnADeliveryOnlyHostReportsTheFixedSentence4628(t *testing.T) {
	f := newRelaunch4628(t)
	f.p.SetDeliveryOnly("this machine runs /opt/private/os, which cannot launch")
	f.deliver(relaunchOp4628(grant4628), 1)
	r := only(t, f.srv)
	if r.outcome != Failed || r.reason != relaunchReason(RelaunchDeliveryOnly) {
		t.Fatalf("report = %+v", r)
	}
	if len(f.launches()) != 0 {
		t.Fatal("a delivery-only host launched")
	}
}

// ---- exactly once ----

// scriptServer4628 answers the SUCCEEDED asks from a script (nil = fall through to the fake, which records success).
type scriptServer4628 struct {
	*fakeServer
	mu      sync.Mutex
	answers []error
	asks    int
	fails   int
}

func (s *scriptServer4628) Report(ctx context.Context, id, outcome, worktree, reason string) (Operation, error) {
	s.mu.Lock()
	if outcome == Failed {
		s.fails++
	}
	if outcome == Succeeded && s.asks < len(s.answers) {
		a := s.answers[s.asks]
		s.asks++
		s.mu.Unlock()
		if a != nil {
			return Operation{}, a
		}
		return s.fakeServer.Report(ctx, id, outcome, worktree, reason)
	}
	s.mu.Unlock()
	return s.fakeServer.Report(ctx, id, outcome, worktree, reason)
}

func TestRelaunchRedeemedBeforeARestartLaunchesNothing4628(t *testing.T) {
	// Gate (d): the host dies between the launch and the first ask; the restarted host is re-delivered the operation
	// with its grant null (the agent redeemed it) and launches nothing.
	f := newRelaunch4628(t)
	f.host.agent = &fakeAgent{done: make(chan struct{}), pid: 4242}
	f.host.alive = map[int]bool{4242: true}
	f.p.sleep = func(context.Context, time.Duration) error { return context.Canceled } // killed before the first wait's ask
	f.srv.notDone["r1"] = 1
	f.p.workerRelaunch(context.Background(), relaunchOp4628(grant4628))
	if len(f.launches()) != 1 || len(f.srv.finalReports()) != 0 {
		t.Fatalf("before the restart: launches=%d reports=%+v", len(f.launches()), f.srv.finalReports())
	}

	// The restart: a new poller on the same state file and host.
	st, err := LoadState(f.p.startCfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	srv2 := &fakeServer{notDone: map[string]int{}, endedOnce: map[string]bool{}}
	p2 := New(f.p.startCfg, srv2, f.host, st, hostKey, nil)
	p2.EnableOrcaLaunch(f.host.orcaLaunch, ConfigProfiles{Cfg: f.p.startCfg, Get: p2.Current})
	p2.SetServer(server4628)
	p2.sleep = func(context.Context, time.Duration) error { return nil }
	step(t, p2)
	srv2.batches = [][]Operation{{relaunchOp4628("")}}
	step(t, p2)
	if len(f.launches()) != 1 {
		t.Fatalf("the restarted host launched again: %d", len(f.launches()))
	}
	if r := only(t, srv2); r.outcome != Succeeded {
		t.Fatalf("the restarted host's one answer = %+v, want the SUCCEEDED ask", r)
	}

	// And a fresh grant (the first expired) while the first agent still runs: refused, nothing stopped.
	srv3 := &fakeServer{notDone: map[string]int{"r1": 1}, endedOnce: map[string]bool{}}
	p2.server = srv3
	srv3.batches = [][]Operation{{relaunchOp4628(grant4628 + "-fresh")}}
	step(t, p2)
	if r := only(t, srv3); r.outcome != Failed || !strings.HasPrefix(r.reason, RelaunchAgentLive+": ") {
		t.Fatalf("a second grant while the first agent runs: %+v", r)
	}
	if f.host.agent.terminations() != 0 || len(f.launches()) != 1 {
		t.Fatal("the second delivery stopped or replaced the first agent")
	}
}

func TestRelaunchAlreadyReportedStopsOnlyOnARecordedFailure4628(t *testing.T) {
	for _, tc := range []struct {
		recorded string
		stops    int
	}{{"FAILED", 1}, {"SUCCEEDED", 0}} {
		t.Run(tc.recorded, func(t *testing.T) {
			f := newRelaunch4628(t)
			s := &scriptServer4628{fakeServer: f.srv, answers: []error{ErrNotDone, ErrFinalWithRecorded("RELAUNCH_REFUSED", tc.recorded)}}
			f.p.server = s
			f.p.workerRelaunch(context.Background(), relaunchOp4628(grant4628))
			if got := f.host.agent.terminations(); got != tc.stops {
				t.Errorf("stops = %d, want %d", got, tc.stops)
			}
			if s.fails != 0 || len(f.srv.finalReports()) != 0 {
				t.Errorf("an ALREADY_REPORTED answer was followed by a report: fails=%d %+v", s.fails, f.srv.finalReports())
			}
			f.leaks()
		})
	}
}

func TestRelaunchAgentExitBeforeTheRedeemIsNotRedeemed4628(t *testing.T) {
	f := newRelaunch4628(t)
	f.host.agent = &fakeAgent{done: make(chan struct{})}
	close(f.host.agent.done)
	f.srv.notDone["r1"] = 99
	f.p.workerRelaunch(context.Background(), relaunchOp4628(grant4628))
	r := only(t, f.srv)
	if r.outcome != Failed || r.reason != relaunchReason(RelaunchNotRedeemed) {
		t.Fatalf("report = %+v", r)
	}
	if f.host.agent.terminations() != 1 {
		t.Error("what the exited agent left was not stopped")
	}
}

func TestRelaunchWaitEndsWithTheGrantsLifetimeFromTheCollect4628(t *testing.T) {
	// Gate (c): the wait is measured from the moment this host asked for the collect, so it never outlives the grant
	// the server minted in that collect. Here the collect was asked LaunchGrantTTL - 2 bind polls ago.
	f := newRelaunch4628(t)
	s := &scriptServer4628{fakeServer: f.srv}
	for i := 0; i < 100; i++ {
		s.answers = append(s.answers, ErrNotDone)
	}
	f.p.server = s
	op := relaunchOp4628(grant4628)
	op.CollectAsked = f.p.now().Add(-LaunchGrantTTL + 2*f.p.BindPoll)
	f.p.workerRelaunch(context.Background(), op)
	r := only(t, f.srv)
	if r.outcome != Failed || r.reason != relaunchReason(RelaunchNotRedeemed) {
		t.Fatalf("report = %+v", r)
	}
	if s.asks > 4 {
		t.Errorf("the host asked %d times: its wait outlived the grant collected %s ago", s.asks, LaunchGrantTTL-2*f.p.BindPoll)
	}
	if f.host.agent.terminations() != 1 {
		t.Error("the unredeemed agent was not stopped")
	}
}

func TestRelaunchWithASpentGrantLaunchesAndReportsNothing4628(t *testing.T) {
	f := newRelaunch4628(t)
	f.srv.notDone["r1"] = 1
	op := relaunchOp4628(grant4628)
	op.CollectAsked = f.p.now().Add(-LaunchGrantTTL - time.Second)
	f.p.workerRelaunch(context.Background(), op)
	if len(f.launches()) != 0 || len(f.srv.finalReports()) != 0 {
		t.Fatalf("a spent grant: launches=%d reports=%+v", len(f.launches()), f.srv.finalReports())
	}
	if release, err := f.p.reserveWorktreeLaunch("repo/iris"); err != nil {
		t.Fatalf("the deferred relaunch left its reservation held: %v", err)
	} else {
		release()
	}
}

func TestRelaunchUnclearAnswersGiveUpWithNothingStopped4628(t *testing.T) {
	f := newRelaunch4628(t)
	s := &scriptServer4628{fakeServer: f.srv, answers: []error{ErrNotDone}}
	for i := 0; i < 1000; i++ {
		s.answers = append(s.answers, errors.New("connection reset"))
	}
	f.p.server = s
	f.p.workerRelaunch(context.Background(), relaunchOp4628(grant4628))
	if f.host.agent.terminations() != 0 || s.fails != 0 || len(f.srv.finalReports()) != 0 {
		t.Fatalf("unclear answers decided something: stops=%d fails=%d", f.host.agent.terminations(), s.fails)
	}
	if s.asks >= len(s.answers) {
		t.Fatal("the asking never gave up")
	}
	f.leaks()
}

func TestRelaunchFailedReportIsSentAtMostTwice4628(t *testing.T) {
	f := newRelaunch4628(t)
	f.p.startCfg.Capabilities = nil
	s := &scriptServer4628{fakeServer: f.srv, answers: []error{ErrNotDone}}
	f.srv.reportErr = nil
	f.p.server = &failingFailServer4628{scriptServer4628: s}
	f.p.workerRelaunch(context.Background(), relaunchOp4628(grant4628))
	if s.fails != 2 {
		t.Fatalf("an unanswered FAILED report was sent %d times, want 2 (once more, then left for the server's timeout)", s.fails)
	}
	f2 := newRelaunch4628(t)
	f2.p.startCfg.Capabilities = nil
	s2 := &scriptServer4628{fakeServer: f2.srv, answers: []error{ErrNotDone}}
	f2.p.server = &finalFailServer4628{scriptServer4628: s2}
	f2.p.workerRelaunch(context.Background(), relaunchOp4628(grant4628))
	if s2.fails != 1 {
		t.Fatalf("a FAILED report answered ALREADY_REPORTED was sent %d times, want 1", s2.fails)
	}
}

type failingFailServer4628 struct{ *scriptServer4628 }

func (s *failingFailServer4628) Report(ctx context.Context, id, outcome, worktree, reason string) (Operation, error) {
	if outcome == Failed {
		s.mu.Lock()
		s.fails++
		s.mu.Unlock()
		return Operation{}, errors.New("no answer")
	}
	return s.scriptServer4628.Report(ctx, id, outcome, worktree, reason)
}

type finalFailServer4628 struct{ *scriptServer4628 }

func (s *finalFailServer4628) Report(ctx context.Context, id, outcome, worktree, reason string) (Operation, error) {
	if outcome == Failed {
		s.mu.Lock()
		s.fails++
		s.mu.Unlock()
		return Operation{}, ErrFinalWithRecorded("already", "FAILED")
	}
	return s.scriptServer4628.Report(ctx, id, outcome, worktree, reason)
}

// Gate (e): the host never redeems a relaunch grant. Only `team session redeem-relaunch` calls the mutation, and
// nothing in the host's packages reaches it.
func TestTheHostNeverRedeemsARelaunchGrant4628(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := filepath.Join("internal", "cmd", "team", "session_redeem_relaunch.go")
	err := filepath.Walk(filepath.Join(root, "internal"), func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if strings.HasPrefix(rel, filepath.Join("internal", "api", "gen")) {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "RedeemRelaunchGrant(") && rel != allowed {
			t.Errorf("%s calls RedeemRelaunchGrant: only the relaunched agent redeems (gate condition (e))", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The first scan picks the target among the worker's trees by every field: a second tree bound to another session, App,
// worker or server must not stop a relaunch whose own tree matches, and an untrusted binding on any tree refuses.
func TestRelaunchPicksTheOneTreeBoundToTheSession4628(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		worker, session, app, server string
		mode                         os.FileMode
		want                         string
	}{
		{"another session", worker4628, "sess-other", app4628, server4628, 0o600, Succeeded},
		{"another App", worker4628, session4628, "app-other", server4628, 0o600, Succeeded},
		{"another worker", "id-other", session4628, app4628, server4628, 0o600, Succeeded},
		{"another server", worker4628, session4628, app4628, "https://other.example", 0o600, Succeeded},
		{"untrusted", worker4628, "sess-other", app4628, server4628, 0o660, Failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRelaunch4628(t)
			w := f.p.startCfg.Workers["iris"]
			w.Worktrees = append(w.Worktrees, "repo/iris2")
			f.p.startCfg.Workers["iris"] = w
			plantBinding4628(t, f.p.startCfg.WorktreePath("repo/iris2"), tc.worker, tc.session, tc.app, tc.server, tc.mode)
			f.deliver(relaunchOp4628(grant4628), 2)
			r := only(t, f.srv)
			if r.outcome != tc.want {
				t.Fatalf("report = %+v, want %s", r, tc.want)
			}
			if tc.want == Succeeded && (len(f.launches()) != 1 || f.launches()[0].Dir != f.dir) {
				t.Fatalf("the relaunch did not launch in the one matching tree: %+v", f.launches())
			}
			if tc.want == Failed && !strings.HasPrefix(r.reason, RelaunchSessionMismatch+": ") {
				t.Fatalf("report = %+v", r)
			}
		})
	}
}

// Under the binding lock the binding is read again: one that changed since the scan refuses.
func TestRelaunchRereadsTheBindingUnderTheLock4628(t *testing.T) {
	for _, field := range []string{"session", "App", "worker", "server", "untrusted"} {
		t.Run(field, func(t *testing.T) {
			f := newRelaunch4628(t)
			reads := 0
			f.p.relaunchBinding = func(dir string) (hostrelaunch.Binding, error) {
				reads++
				b := hostrelaunch.Binding{AppID: app4628, WorkerID: worker4628, SessionID: session4628, Server: server4628, Usable: true}
				if reads == 1 {
					return b, nil
				}
				switch field {
				case "session":
					b.SessionID = "sess-new"
				case "App":
					b.AppID = "app-new"
				case "worker":
					b.WorkerID = "id-new"
				case "server":
					b.Server = "https://new.example"
				case "untrusted":
					return hostrelaunch.Binding{}, errors.New("not trusted")
				}
				return b, nil
			}
			f.deliver(relaunchOp4628(grant4628), 1)
			if r := only(t, f.srv); r.outcome != Failed || !strings.HasPrefix(r.reason, RelaunchSessionMismatch+": ") {
				t.Fatalf("report = %+v", r)
			}
			if len(f.launches()) != 0 {
				t.Fatal("a binding that changed before the lock was launched under")
			}
		})
	}
}

// An operation naming no App, or a host that knows no server, matches no binding, even one that names none either.
func TestRelaunchMatchesNoBindingWithoutAnAppOrServer4628(t *testing.T) {
	for _, tc := range []struct{ name, app, server string }{{"no App", "", server4628}, {"no server", app4628, ""}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRelaunch4628(t)
			f.p.SetServer(tc.server)
			f.p.relaunchBinding = func(string) (hostrelaunch.Binding, error) {
				return hostrelaunch.Binding{AppID: tc.app, WorkerID: worker4628, SessionID: session4628, Server: tc.server, Usable: true}, nil
			}
			op := relaunchOp4628(grant4628)
			op.AppID = tc.app
			f.deliver(op, 1)
			if r := only(t, f.srv); r.outcome != Failed || !strings.HasPrefix(r.reason, RelaunchSessionMismatch+": ") {
				t.Fatalf("report = %+v", r)
			}
		})
	}
}

// slowCollect4628 is a collect whose answer takes most of the grant's lifetime to arrive: the server minted the grant
// when the request reached it, so the host's wait must count from when it asked, not from when the answer came.
type slowCollect4628 struct {
	*scriptServer4628
	p    *Poller
	took time.Duration
}

func (s *slowCollect4628) Collect(ctx context.Context) ([]Operation, error) {
	ops, err := s.scriptServer4628.Collect(ctx)
	_ = s.p.sleep(ctx, s.took)
	return ops, err
}

func TestRelaunchWaitCountsFromTheCollectRequest4628(t *testing.T) {
	f := newRelaunch4628(t)
	s := &scriptServer4628{fakeServer: f.srv}
	for i := 0; i < 1000; i++ {
		s.answers = append(s.answers, ErrNotDone)
	}
	f.p.server = &slowCollect4628{scriptServer4628: s, p: f.p, took: LaunchGrantTTL - 2*f.p.BindPoll}
	f.srv.batches = [][]Operation{{relaunchOp4628(grant4628)}}
	step(t, f.p)
	if r := only(t, f.srv); r.outcome != Failed || r.reason != relaunchReason(RelaunchNotRedeemed) {
		t.Fatalf("report = %+v", r)
	}
	if s.asks > 4 {
		t.Errorf("the host asked %d times: it counted the grant's lifetime from the collect's answer, not its request", s.asks)
	}
}

// Review P3s at b9f1d0fa (BLIND P3-1, SECURITY): the first ask's "launch on nothing but NOT_DONE" guard had no pin of its
// own (the unclear-answer test above covers only the wait loop).
func TestRelaunchUnclearFirstAnswerLaunchesNothing4628(t *testing.T) {
	f := newRelaunch4628(t)
	s := &scriptServer4628{fakeServer: f.srv, answers: []error{errors.New("connection reset")}}
	f.p.server = s
	f.p.workerRelaunch(context.Background(), relaunchOp4628(grant4628))
	if len(f.launches()) != 0 {
		t.Fatalf("an unclear first answer launched: %d", len(f.launches()))
	}
	if s.fails != 0 || len(f.srv.finalReports()) != 0 {
		t.Fatalf("an unclear first answer reported: fails=%d %+v", s.fails, f.srv.finalReports())
	}
}

// Review P3s at b9f1d0fa (BLIND P3-2, SECURITY): a launch error that echoes the grant (Orca repeating the environment
// back) reaches the host's log scrubbed. relaunchCause scrubs only the host key, so this is relaunchLocal's own pin.
func TestRelaunchLaunchErrorEchoingTheGrantIsScrubbed4628(t *testing.T) {
	f := newRelaunch4628(t)
	f.srv.notDone["r1"] = 1
	f.host.launchErr = errors.New("orca: env AMALIT_LAUNCH_GRANT=" + grant4628 + " refused")
	f.p.workerRelaunch(context.Background(), relaunchOp4628(grant4628))
	r := only(t, f.srv)
	if r.outcome != Failed || !strings.HasPrefix(r.reason, RelaunchLaunchFailed+": ") {
		t.Fatalf("report = %+v", r)
	}
	f.leaks()
	f.mu.Lock()
	evs := fmt.Sprintf("%+v", f.events)
	f.mu.Unlock()
	if !strings.Contains(evs, "[redacted]") {
		t.Fatalf("the launch error's detail did not reach the log scrubbed: %s", evs)
	}
}

// Review P3s at b9f1d0fa (LOCAL F1, BLIND P3-3): with the operation's worker column empty, the args' worker id is the
// one every step uses, so a stopped, unredeemed agent leaves no record behind under it.
func TestRelaunchWithoutAWorkerColumnForgetsTheStoppedAgent4628(t *testing.T) {
	f := newRelaunch4628(t)
	f.host.agent = &fakeAgent{done: make(chan struct{})}
	close(f.host.agent.done)
	f.srv.notDone["r1"] = 99
	op := relaunchOp4628(grant4628)
	op.WorkerID = ""
	f.p.workerRelaunch(context.Background(), op)
	if r := only(t, f.srv); r.outcome != Failed || r.reason != relaunchReason(RelaunchNotRedeemed) {
		t.Fatalf("report = %+v", r)
	}
	f.p.mu.Lock()
	_, agent := f.p.agents[worker4628]
	_, session := f.p.agentSessions[worker4628]
	f.p.mu.Unlock()
	if agent || session {
		t.Fatalf("the stopped agent's records stayed under the args' worker id: agent=%v session=%v", agent, session)
	}
}
