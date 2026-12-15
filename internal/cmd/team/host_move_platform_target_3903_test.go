package team

// hadron-cli#3903: `team host move` to a target host that takes its workers
// from the platform (`team host run` with no --config). Under a server-held
// setup such a host registers a worker only once it is assigned there, from its
// next check-in, and it has no host.yaml for the target run to read.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/hostcred"
	"github.com/hadron-memory/hadron-cli/internal/hostfacts"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// toPlatformWorld is a source (orca1, with or without a host.yaml) and a
// platform-run target (m1, no host.yaml), against one platform.
type toPlatformWorld struct {
	platform *movePlatform
	url      string
	source   moveMachine
	target   moveMachine // only its tree is used: m1 has no host.yaml
	procs    *moveProcs
}

func newToPlatformWorld(t *testing.T, joinedSource bool) *toPlatformWorld {
	t.Helper()
	for _, env := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "HADRON_CONFIG_DIR"} {
		t.Setenv(env, t.TempDir())
	}
	t.Setenv("HADRON_TOKEN", "tok")
	w := &toPlatformWorld{platform: &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, platformTarget: true, joined: joinedSource}}
	w.url = w.platform.serve(t).URL
	w.source, w.target = newMoveMachine(t), newMoveMachine(t)
	w.source.bind(t)
	w.procs = seamMove(t, w.source.tree, stepIdle)

	// A machine holds one host credential per server and App: the test is one
	// machine, so it holds the one of the host whose run comes first.
	if joinedSource {
		putHostCred(t, w.url, "orca1", "hdr_app_joinedhostkey")
	} else {
		putHostCred(t, w.url, "m1", "hdr_app_targethostkey")
	}

	of, oe, oa := hostMoveFacts, hostMoveReportEvery, hostMoveAccounts
	t.Cleanup(func() { hostMoveFacts, hostMoveReportEvery, hostMoveAccounts = of, oe, oa })
	hostMoveReportEvery = time.Millisecond
	trees := map[string]string{"orca1": w.source.tree, "m1": w.target.tree}
	hostMoveFacts = func(host string) *hostfacts.Facts {
		tree := trees[host]
		f := hostfacts.New(func(_ context.Context, argv []string) orcaterm.Result {
			var result string
			switch strings.Join(argv[:2], " ") {
			case "repo list":
				result = fmt.Sprintf(`{"repos":[{"id":"r1","path":%q,"displayName":"repo"}]}`, filepath.Dir(tree))
			case "worktree list":
				result = fmt.Sprintf(`{"worktrees":[{"id":"w1","repoId":"r1","path":%q}]}`, tree)
			default:
				return orcaterm.Result{Code: 1}
			}
			return orcaterm.Result{Stdout: `{"ok":true,"result":` + result + `}`}
		})
		f.LookPath = func(string) (string, error) { return "/usr/bin/orca", nil }
		return f
	}
	// m1's accounts file has the assignment's account, as its poller reads it.
	hostMoveAccounts = func(*hostfacts.Facts) hostpoller.AccountLookup {
		return hostpoller.AccountLookup{
			Program: func(string) (string, *hostfacts.Missing) { return "/usr/bin/claude", nil },
			Load: func() (hostfacts.Accounts, error) {
				return hostfacts.Accounts{Present: true, Entries: map[string]hostfacts.Entry{"acct": {Family: "claude", Program: "/opt/acct/claude"}}, Names: []string{"acct"}}, nil
			},
			IsExecutable: func(string) bool { return true },
			IsDir:        func(string) bool { return true },
		}
	}
	return w
}

// receiptWritten: the source run has written the whole receipt, not only
// created the file.
func receiptWritten(path string) bool {
	raw, err := os.ReadFile(path)
	return err == nil && json.Valid(raw)
}

func putHostCred(t *testing.T, server, host, key string) {
	t.Helper()
	store, err := hostcred.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Unlock()
	if err := store.Put(hostcred.Entry{Server: server, AppID: "app1", HostID: host, Key: key}); err != nil {
		t.Fatal(err)
	}
}

func (w *toPlatformWorld) run(args ...string) (string, error) {
	return w.runHosts("orca1", "m1", args...)
}

func (w *toPlatformWorld) runHosts(from, to string, args ...string) (string, error) {
	streams, out, _ := output.Test()
	return w.runWith(streams, out, from, to, args...)
}

func (w *toPlatformWorld) runWith(streams *output.IOStreams, out *bytes.Buffer, from, to string, args ...string) (string, error) {
	f := &cmdutil.Factory{IOStreams: streams, ServerFlag: w.url, AppFlag: "hrn:app:example.com:team", JSON: true}
	c := newCmdTeamHostMove(f)
	c.SetArgs(append([]string{moveWorkerURN, "--from", from, "--to", to, "--report-timeout", "2s"}, args...))
	c.SetContext(context.Background())
	c.SilenceUsage, c.SilenceErrors = true, true
	err := c.Execute()
	return out.String(), err
}

// sourceArgs are the source run's own: its --config, unless it is joined.
func (w *toPlatformWorld) sourceArgs(args ...string) []string {
	if w.platform.joined {
		return args
	}
	return append([]string{"--config", w.source.config}, args...)
}

// targetRun is m1's run with the receipt, and no --config: m1 has none.
// setAgents sets the fake census, which a joined source run reads meanwhile.
func (p *moveProcs) setAgents(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.agents = n
}

func (w *toPlatformWorld) targetRun(t *testing.T, receipt string) string {
	t.Helper()
	w.procs.setAgents(0)
	w.procs.bindAs = func() { w.target.bind(t) }
	before := len(w.procs.launched)
	out, err := w.run("--receipt", receipt, "--yes")
	if err != nil {
		t.Fatalf("target: %v (%s)", err, w.platform.log())
	}
	if got := len(w.procs.launched) - before; got != 1 {
		t.Fatalf("target launched %d agent(s), want 1", got)
	}
	return out
}

// sourceThenTarget runs the source step, and the target step while it runs.
func (w *toPlatformWorld) sourceThenTarget(t *testing.T, sourceArgs ...string) (targetOut string) {
	t.Helper()
	receiptPath := filepath.Join(t.TempDir(), "r.json")
	args := w.sourceArgs(append([]string{"--repo", "owner/repo", "--receipt-out", receiptPath, "--yes"}, sourceArgs...)...)
	if !w.platform.joined {
		if _, err := w.run(args...); err != nil {
			t.Fatalf("source: %v (%s)", err, w.platform.log())
		}
		return w.targetRun(t, receiptPath)
	}
	type result struct {
		out string
		err error
	}
	source := make(chan result, 1)
	go func() {
		out, err := w.run(args...)
		source <- result{out, err}
	}()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if receiptWritten(receiptPath) {
			break
		}
		select {
		case r := <-source:
			t.Fatalf("the source run ended before printing a receipt: %v (%s)", r.err, w.platform.log())
		case <-time.After(time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("no receipt: %s", w.platform.log())
		}
	}
	// The source run read its key at its start; the target run is m1's.
	putHostCred(t, w.url, "m1", "hdr_app_targethostkey")
	targetOut = w.targetRun(t, receiptPath)
	select {
	case r := <-source:
		if r.err != nil {
			t.Fatalf("source: %v", r.err)
		}
		return targetOut
	case <-time.After(5 * time.Second):
		t.Fatalf("the source run did not end after the takeover: %s", w.platform.log())
	}
	return ""
}

// The whole move to a host with no host.yaml, from either kind of source: the
// source run assigns m1 under the hold, waits for m1 to register the worker,
// and only then has it create the worktree; m1's run launches with m1's own
// assignment and resumes the same session.
func TestHostMoveToAPlatformRunTarget3903(t *testing.T) {
	for name, joined := range map[string]bool{"--config source": false, "joined source": true} {
		t.Run(name, func(t *testing.T) {
			w := newToPlatformWorld(t, joined)
			w.platform.checkIns = 2 // m1 checks in a little after the assignment
			targetOut := w.sourceThenTarget(t)

			want := "SetWorkerLeaveAlone(true) TeamHostAssignWithProfile IssueHostOperation TeamHostUnassign SetWorkerLeaveAlone(false)"
			if got := strings.Join(w.platform.writes(), " "); got != want {
				t.Fatalf("writes = %q, want %q", got, want)
			}
			ops := w.platform.ops
			assign, create := slices.Index(ops, "TeamHostAssignWithProfile"), slices.Index(ops, "IssueHostOperation")
			registers := slices.Index(ops, "HostRegistrationsPage(m1 registers)")
			if registers < assign || create < registers {
				t.Fatalf("the worktree must be asked for once m1 registers the worker, after the assignment: %v", ops)
			}
			// The source agent stops only after m1 has taken the worker up.
			if stopped := w.procs.stoppedDirs(); len(stopped) != 1 || stopped[0] != w.source.tree {
				t.Fatalf("stopped = %v", stopped)
			}
			spec := w.procs.launched[len(w.procs.launched)-1]
			env := strings.Join(spec.Env, "\n")
			if spec.Dir != w.target.tree || !strings.Contains(env, "HADRON_LAUNCHED_WORKER=wkr1") || !strings.Contains(env, "HADRON_LAUNCHED_SERVER="+w.url) || strings.Contains(env, "HADRON_LAUNCH_GRANT") {
				t.Fatalf("spec = %+v", spec)
			}
			// m1's own assignment: its model, and its account's program.
			if !slices.Contains(spec.Argv, "/opt/acct/claude") || !strings.Contains(strings.Join(spec.Argv, " "), "--model opus") {
				t.Fatalf("the launch is not the assignment's profile: %q", spec.Argv)
			}
			if !strings.Contains(spec.Prompt, "hadron team session start") || !strings.Contains(spec.Prompt, "do not pass --as") || slices.Contains(spec.Argv, "--as") {
				t.Fatalf("the agent must resume the open session, never bind with --as: %+v", spec)
			}
			var dto map[string]any
			if err := json.Unmarshal([]byte(targetOut), &dto); err != nil {
				t.Fatal(err)
			}
			if dto["phase"] != "target" || dto["sessionId"] != "s1" || dto["launched"] != true || dto["worktree"] != w.target.tree {
				t.Fatalf("target dto = %s", targetOut)
			}
			if b := boundSession(t, w.target.tree); b != "s1" {
				t.Fatalf("m1's worktree is bound to %q", b)
			}
			if w.platform.held {
				t.Fatalf("the hold outlived the move")
			}
		})
	}
}

func boundSession(t *testing.T, tree string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(tree, ".git", "hadron-team-session.json"))
	if err != nil {
		return ""
	}
	var b struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	return b.SessionID
}

// Hugo's case, in both orders: a worker placed on m1 before the run. Once m1
// has checked in with the placement the move goes on; before that it is
// refused with nothing written, and the refusal says the worker is placed and
// waits for m1's next check-in, not to edit a host.yaml m1 does not have.
func TestHostMoveToAPlacementTheTargetHasOrHasNotCheckedInWith3903(t *testing.T) {
	t.Run("not checked in yet", func(t *testing.T) {
		w := newToPlatformWorld(t, false)
		w.platform.assigned["m1"] = true
		w.platform.noCheckIn = true
		_, err := w.run(w.sourceArgs("--repo", "owner/repo", "--yes")...)
		if exitcode.FromError(err) != exitcode.Conflict {
			t.Fatalf("exit %d: %v", exitcode.FromError(err), err)
		}
		for _, says := range []string{"placed on the target host", "next check-in", "every 30 s"} {
			if !strings.Contains(err.Error(), says) {
				t.Errorf("the refusal does not say %q: %v", says, err)
			}
		}
		if strings.Contains(err.Error(), "add the worker to its host.yaml") {
			t.Errorf("the refusal names a step a platform-run host has no use for: %v", err)
		}
		if len(w.platform.writes()) != 0 || len(w.procs.stoppedDirs()) != 0 {
			t.Fatalf("wrote %v, stopped %v", w.platform.writes(), w.procs.stoppedDirs())
		}
	})
	t.Run("checked in", func(t *testing.T) {
		w := newToPlatformWorld(t, false)
		w.platform.assigned["m1"] = true
		w.platform.checkedIn = true
		w.sourceThenTarget(t)
		// Its own assignment stays as it was; only the worktree was asked for.
		if got, want := strings.Join(w.platform.writes(), " "), "IssueHostOperation SetWorkerLeaveAlone(true) TeamHostUnassign SetWorkerLeaveAlone(false)"; got != want {
			t.Fatalf("writes = %q, want %q", got, want)
		}
	})
}

// A target that never registers the worker after its assignment: nothing is
// stopped, the run takes its own assignment off again, and then its hold.
func TestHostMoveUndoesAnAssignmentTheTargetNeverTakesUp3903(t *testing.T) {
	for name, joined := range map[string]bool{"--config source": false, "joined source": true} {
		t.Run(name, func(t *testing.T) {
			w := newToPlatformWorld(t, joined)
			w.platform.noCheckIn = true
			_, err := w.run(w.sourceArgs("--repo", "owner/repo", "--timeout", "30ms", "--yes")...)
			if exitcode.FromError(err) != exitcode.Conflict || !strings.Contains(err.Error(), "did not register the worker") {
				t.Fatalf("exit %d: %v", exitcode.FromError(err), err)
			}
			if got, want := strings.Join(w.platform.writes(), " "), "SetWorkerLeaveAlone(true) TeamHostAssignWithProfile TeamHostUnassign SetWorkerLeaveAlone(false)"; got != want {
				t.Fatalf("writes = %q, want %q", got, want)
			}
			if w.platform.assigned["m1"] || !w.platform.assigned["orca1"] || w.platform.held || len(w.procs.stoppedDirs()) != 0 {
				t.Fatalf("assigned %v, held %t, stopped %v", w.platform.assigned, w.platform.held, w.procs.stoppedDirs())
			}
		})
	}
}

// While the leave-alone mark stands no host's repair relaunch starts an agent:
// not m1's, even with a binding an earlier move left in its worktree, and not
// the source's, which stays assigned and bound with its agent stopped.
// Interrupted run (a), ended after the placement and before the source agent
// stops, keeps that state; repeating the source run then completes the move.
func TestHostMovePlatformTargetRepairsNothingWhileTheSourceRuns3903(t *testing.T) {
	w := newToPlatformWorld(t, false)
	leftBinding(t, w.target.tree, w.url)
	leftBinding(t, w.source.tree, w.url)
	repair := &targetRepair{t: t, url: w.url, tree: w.target.tree, journal: moveJournal{}}
	sourceRepair := &targetRepair{t: t, host: "orca1", url: w.url, tree: w.source.tree, journal: moveJournal{}}

	// (a): as a killed run leaves it, with nothing stopped and nothing undone.
	w.platform.ignoresHold, w.platform.refuseUnassign = true, true
	if _, err := w.run(w.sourceArgs("--repo", "owner/repo", "--yes")...); err == nil {
		t.Fatal("source run (a) was to fail before the stop")
	}
	w.platform.ignoresHold, w.platform.refuseUnassign = false, false
	if !w.platform.held || !w.platform.assigned["m1"] || !w.platform.assigned["orca1"] || w.procs.agents != 1 {
		t.Fatalf("after (a): held %t, assigned %v, agents %d", w.platform.held, w.platform.assigned, w.procs.agents)
	}
	repair.run()
	if repair.launches != 0 {
		t.Fatalf("m1 relaunched the placed worker while the source agent ran")
	}

	// The repeat finds m1's placement, keeps it, and goes on; m1 sweeps once
	// more just before the source agent is stopped.
	stop := hostMoveStop
	hostMoveStop = func(ctx context.Context, dir string) error {
		repair.run()
		if repair.launches != 0 {
			t.Errorf("m1 relaunched the placed worker before the source agent was stopped")
		}
		return stop(ctx, dir)
	}
	writes := len(w.platform.writes())
	receiptPath := filepath.Join(t.TempDir(), "r.json")
	if _, err := w.run(w.sourceArgs("--receipt-out", receiptPath, "--yes")...); err != nil {
		t.Fatalf("repeated source run: %v (%s)", err, w.platform.log())
	}
	if got := w.platform.writes()[writes:]; len(got) != 0 {
		t.Fatalf("the repeat must keep m1's placement, its worktree and the mark: %v", got)
	}
	// Until the target run takes over, the dark worker is neither host's to start.
	repair.run()
	sourceRepair.run()
	if repair.launches != 0 || sourceRepair.launches != 0 {
		t.Fatalf("relaunched while the mark stood: m1 %d, orca1 %d", repair.launches, sourceRepair.launches)
	}
	w.targetRun(t, receiptPath)
	sourceRepair.run()
	if sourceRepair.launches != 0 || w.platform.held {
		t.Fatalf("after the move: orca1 launched %d, held %t", sourceRepair.launches, w.platform.held)
	}
}

// Interrupted run (b), stopped after the source agent stops and before m1
// binds: repeating the target run launches and resumes, and nothing is undone,
// also once the source is unassigned and can report no more. If m1's repair
// relaunches the worker once the mark is off, the run starts no second agent.
func TestHostMovePlatformTargetAfterAnInterruptedTargetRun3903(t *testing.T) {
	newMoved := func(t *testing.T) (*toPlatformWorld, string) {
		w := newToPlatformWorld(t, false)
		receiptPath := filepath.Join(t.TempDir(), "r.json")
		if _, err := w.run(w.sourceArgs("--repo", "owner/repo", "--receipt-out", receiptPath, "--yes")...); err != nil {
			t.Fatalf("source: %v (%s)", err, w.platform.log())
		}
		return w, receiptPath
	}
	t.Run("the launch failed", func(t *testing.T) {
		w, receipt := newMoved(t)
		launch := hostMoveLaunch
		hostMoveLaunch = func(context.Context, *hostpoller.Config, hostpoller.OrcaLaunchSpec) error {
			return errors.New("orca refused")
		}
		w.procs.agents = 0
		_, err := w.run("--receipt", receipt, "--yes")
		if exitcode.FromError(err) != exitcode.Error || !strings.Contains(err.Error(), "run this again") {
			t.Fatalf("interrupted target run: %v", err)
		}
		if boundSession(t, w.target.tree) != "" {
			t.Fatalf("bound without an agent")
		}
		if w.platform.assigned["orca1"] || w.platform.held {
			t.Fatalf("the run was to end after the unassign and the release: %s", w.platform.log())
		}
		hostMoveLaunch = launch
		reads := w.platform.reports
		w.targetRun(t, receipt)
		if w.platform.reports != reads {
			t.Errorf("the repeat read the report of a source that sends none")
		}
	})
	t.Run("m1 relaunched it once the mark was off", func(t *testing.T) {
		w, receipt := newMoved(t)
		w.procs.agents = 0
		w.procs.bindAs = func() { t.Errorf("launched a second agent") }
		w.platform.onRelease = func() {
			w.target.bind(t)
			w.procs.setAgents(1)
		}
		for _, run := range []string{"the run", "its repeat"} {
			out, err := w.run("--receipt", receipt, "--yes")
			if err != nil || !strings.Contains(out, `"launched": false`) {
				t.Fatalf("%s: out %s, err %v", run, out, err)
			}
		}
	})
	t.Run("something started there while the run waited", func(t *testing.T) {
		w, receipt := newMoved(t)
		w.procs.agents = 0
		w.procs.bindAs = func() { t.Errorf("launched a second agent") }
		w.platform.onTerminalRead = func() {
			w.target.bind(t)
			w.procs.setAgents(1)
		}
		_, err := w.run("--receipt", receipt, "--yes")
		if exitcode.FromError(err) != exitcode.Conflict || !strings.Contains(err.Error(), "nothing was launched") || !w.platform.held || !w.platform.assigned["orca1"] {
			t.Fatalf("target run: %v (%s)", err, w.platform.log())
		}
	})
}

// The same move between two hosts that each run from a host.yaml.
func TestHostMoveConfigToConfig3903(t *testing.T) {
	platform := movablePlatform()
	url, source, procs := onSource(t, platform, stepIdle)
	receiptPath := filepath.Join(t.TempDir(), "r.json")
	if _, err := runMove(t, url, "--config", source.config, "--receipt-out", receiptPath, "--yes"); err != nil {
		t.Fatalf("source: %v (%s)", err, platform.log())
	}
	if !platform.assigned["orca1"] || !platform.held || len(procs.stopped) != 1 {
		t.Fatalf("the source must stay assigned, and held: %v %t", platform.assigned, platform.held)
	}
	target := newMoveMachine(t)
	target.registered(t, "m1")
	procs = seamMove(t, target.tree, stepIdle)
	procs.agents = 0
	procs.bindAs = func() { target.bind(t) }
	if _, err := runMove(t, url, "--config", target.config, "--receipt", receiptPath, "--yes"); err != nil {
		t.Fatalf("target: %v (%s)", err, platform.log())
	}
	if platform.assigned["orca1"] || platform.held || len(procs.launched) != 1 {
		t.Fatalf("assigned %v held %t launched %d", platform.assigned, platform.held, len(procs.launched))
	}
}

// There and back: orca1 (host.yaml) to m1 (platform-run), then back off m1 by
// #3790's path. The session is the one session throughout and each host keeps
// its worktree.
func TestHostMoveToAPlatformRunTargetAndBack3903(t *testing.T) {
	w := newToPlatformWorld(t, false)
	w.sourceThenTarget(t)
	if boundSession(t, w.target.tree) != "s1" {
		t.Fatalf("m1 is not bound to the session")
	}

	// Back: m1 is now the joined source, orca1 the --config target.
	p := w.platform
	p.mu.Lock()
	p.joined, p.platformTarget, p.joinedFrom, p.joinedTo, p.extraRows, p.ops = true, false, "m1", "orca1", []string{"orca1"}, nil
	p.mu.Unlock()
	// m1's credential, stored for the first move, is the joined source's key.
	w.procs = seamMove(t, w.target.tree, stepIdle)

	receiptPath := filepath.Join(t.TempDir(), "back.json")
	source := make(chan error, 1)
	go func() {
		_, err := w.runHosts("m1", "orca1", "--receipt-out", receiptPath, "--yes")
		source <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if receiptWritten(receiptPath) {
			break
		}
		select {
		case err := <-source:
			t.Fatalf("the source run off m1 ended before its receipt: %v (%s)", err, p.log())
		case <-time.After(time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("no receipt off m1: %s", p.log())
		}
	}
	w.procs.setAgents(0)
	w.procs.bindAs = func() { w.source.bind(t) }
	if _, err := w.runHosts("m1", "orca1", "--config", w.source.config, "--receipt", receiptPath, "--yes"); err != nil {
		t.Fatalf("target run on orca1: %v (%s)", err, p.log())
	}
	select {
	case err := <-source:
		if err != nil {
			t.Fatalf("source run off m1: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("the source run off m1 did not end: %s", p.log())
	}
	if len(w.procs.launched) != 1 || w.procs.launched[0].Dir != w.source.tree {
		t.Fatalf("launched = %+v", w.procs.launched)
	}
	if boundSession(t, w.source.tree) != "s1" || boundSession(t, w.target.tree) != "" {
		t.Fatalf("bindings: orca1 %q, m1 %q", boundSession(t, w.source.tree), boundSession(t, w.target.tree))
	}
	for _, tree := range []string{w.source.tree, w.target.tree} {
		if st, err := os.Stat(tree); err != nil || !st.IsDir() {
			t.Fatalf("a worktree went: %v", err)
		}
	}
	if p.ended || p.held || p.assigned["m1"] || !p.assigned["orca1"] {
		t.Fatalf("ended %t, held %t, assigned %v", p.ended, p.held, p.assigned)
	}
}

// A target run without --config on a machine that holds no credential for
// --to is not that host, and says so; a target that registers the worker but
// not its worktree, with no --repo given, is undone like any failed placement.
func TestHostMoveToAPlatformRunTargetRefusals3903(t *testing.T) {
	t.Run("no credential for --to", func(t *testing.T) {
		w := newToPlatformWorld(t, false)
		receiptPath := filepath.Join(t.TempDir(), "r.json")
		if _, err := w.run(w.sourceArgs("--repo", "owner/repo", "--receipt-out", receiptPath, "--yes")...); err != nil {
			t.Fatalf("source: %v", err)
		}
		putHostCred(t, w.url, "m2", "hdr_app_otherhostkey")
		w.procs.setAgents(0)
		_, err := w.run("--receipt", receiptPath, "--yes")
		if exitcode.FromError(err) != exitcode.NotFound || !strings.Contains(err.Error(), "no host credential for --to") {
			t.Fatalf("exit %d: %v", exitcode.FromError(err), err)
		}
		if len(w.procs.launched) != 0 {
			t.Fatalf("launched %v", w.procs.launched)
		}
	})
	t.Run("registered without the worktree, no --repo", func(t *testing.T) {
		w := newToPlatformWorld(t, false)
		_, err := w.run(w.sourceArgs("--yes")...)
		if exitcode.FromError(err) != exitcode.Usage || !strings.Contains(err.Error(), "--repo") {
			t.Fatalf("exit %d: %v", exitcode.FromError(err), err)
		}
		if got, want := strings.Join(w.platform.writes(), " "), "SetWorkerLeaveAlone(true) TeamHostAssignWithProfile TeamHostUnassign SetWorkerLeaveAlone(false)"; got != want {
			t.Fatalf("writes = %q, want %q", got, want)
		}
		if len(w.procs.stoppedDirs()) != 0 {
			t.Fatalf("stopped %v", w.procs.stoppedDirs())
		}
	})
}
