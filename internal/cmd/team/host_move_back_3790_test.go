package team

// The reverse move (hadron-cli#3790): the worker leaves a host that takes its
// workers from the platform (`team host run` with no --config). Such a host's
// report is refused once it is unassigned, so the source run holds the worker
// leave-alone, stops its agent and keeps reporting, and the target run removes
// the source assignment only after one of those reports.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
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

// backWorld is a joined source (orca1) with no host.yaml and a host.yaml
// target (m1), against one platform.
type backWorld struct {
	platform *movePlatform
	url      string
	source   moveMachine // only its tree is used: the joined host has no host.yaml
	target   moveMachine
	procs    *moveProcs
	text     bool // run without --json
}

func newBackWorld(t *testing.T) *backWorld {
	t.Helper()
	for _, env := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "HADRON_CONFIG_DIR"} {
		t.Setenv(env, t.TempDir())
	}
	t.Setenv("HADRON_TOKEN", "tok")
	w := &backWorld{platform: &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, joined: true, trees: []string{"repo/iris"}}}
	w.url = w.platform.serve(t).URL
	w.source, w.target = newMoveMachine(t), newMoveMachine(t)
	w.source.bind(t)
	w.target.registered(t, "m1")
	w.procs = seamMove(t, w.source.tree, stepIdle)

	store, err := hostcred.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(hostcred.Entry{Server: w.url, AppID: "app1", HostID: "orca1", Key: "hdr_app_joinedhostkey"}); err != nil {
		t.Fatal(err)
	}
	store.Unlock()

	of, oe := hostMoveFacts, hostMoveReportEvery
	t.Cleanup(func() { hostMoveFacts, hostMoveReportEvery = of, oe })
	hostMoveReportEvery = time.Millisecond
	repoDir := filepath.Dir(w.source.tree)
	hostMoveFacts = func(string) *hostfacts.Facts {
		f := hostfacts.New(func(_ context.Context, argv []string) orcaterm.Result {
			var result string
			switch strings.Join(argv[:2], " ") {
			case "repo list":
				result = fmt.Sprintf(`{"repos":[{"id":"r1","path":%q,"displayName":"repo"}]}`, repoDir)
			case "worktree list":
				result = fmt.Sprintf(`{"worktrees":[{"id":"w1","repoId":"r1","path":%q}]}`, w.source.tree)
			default:
				return orcaterm.Result{Code: 1}
			}
			return orcaterm.Result{Stdout: `{"ok":true,"result":` + result + `}`}
		})
		f.LookPath = func(string) (string, error) { return "/usr/bin/orca", nil }
		return f
	}
	return w
}

// run is runMove without its own environment, so two runs can be under way.
func (w *backWorld) run(args ...string) (string, error) {
	streams, out, _ := output.Test()
	return w.runWith(streams, out, args...)
}

func (w *backWorld) runWith(streams *output.IOStreams, out *bytes.Buffer, args ...string) (string, error) {
	f := &cmdutil.Factory{IOStreams: streams, ServerFlag: w.url, AppFlag: "hrn:app:example.com:team", JSON: !w.text}
	c := newCmdTeamHostMove(f)
	c.SetArgs(append([]string{moveWorkerURN, "--from", "orca1", "--to", "m1"}, args...))
	c.SetContext(context.Background())
	c.SilenceUsage, c.SilenceErrors = true, true
	err := c.Execute()
	return out.String(), err
}

func (w *backWorld) ops() []string {
	w.platform.mu.Lock()
	defer w.platform.mu.Unlock()
	return slices.Clone(w.platform.ops)
}

// receipt is a source run's receipt for this move, written by hand for a test
// of the target half alone.
func backReceipt() string {
	return fmt.Sprintf(`{"version":2,"appId":"app1","workerId":"wkr1","sessionId":"s1","from":"orca1","to":"m1","stoppedAt":%q,"sourceAssigned":true}`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339))
}

func TestHostMoveBackFromAJoinedHost3790(t *testing.T) {
	w := newBackWorld(t)
	receiptPath := filepath.Join(t.TempDir(), "r.json")
	type result struct {
		out string
		err error
	}
	source := make(chan result, 1)
	go func() {
		out, err := w.run("--receipt-out", receiptPath, "--yes")
		source <- result{out, err}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(receiptPath); err == nil {
			break
		}
		select {
		case r := <-source:
			t.Fatalf("the source run ended before printing a receipt: %v (%v)", r.err, w.ops())
		case <-time.After(time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("no receipt: %v", w.ops())
		}
	}
	// Nothing has removed the source assignment: the source still reports.
	if got, want := strings.Join(w.platform.writes(), " "), "SetWorkerLeaveAlone(true) TeamHostAssignWithProfile"; got != want {
		t.Fatalf("source writes = %q, want %q", got, want)
	}
	if stopped := w.procs.stoppedDirs(); len(stopped) != 1 || stopped[0] != w.source.tree {
		t.Fatalf("stopped = %v", stopped)
	}

	before := len(w.ops())
	// An earlier move off this host left its binding behind.
	w.target.bind(t)
	w.procs.bindAs = func() {
		if _, err := os.Stat(w.target.binding()); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("launched into a worktree still bound: %v", err)
		}
		w.target.bind(t)
	}
	out, err := w.run("--config", w.target.config, "--receipt", receiptPath, "--yes")
	if err != nil {
		t.Fatalf("target: %v (%v)", err, w.ops())
	}
	var src result
	select {
	case src = <-source:
	case <-time.After(5 * time.Second):
		t.Fatalf("the source run did not end after the takeover: %v", w.ops())
	}
	if src.err != nil {
		t.Fatalf("source: %v", src.err)
	}
	var dto map[string]any
	if err := json.Unmarshal([]byte(src.out), &dto); err != nil {
		t.Fatalf("source --json is not one document: %v (%s)", err, src.out)
	}
	receipt, _ := dto["receipt"].(map[string]any)
	if dto["phase"] != "source" || receipt["sessionId"] != "s1" || receipt["sourceAssigned"] != true {
		t.Fatalf("source dto = %s", src.out)
	}

	// The unassign follows a source report sent while the target run waited.
	ops := w.ops()
	unassign := slices.Index(ops, "TeamHostUnassign")
	if unassign < before || !slices.Contains(ops[before:unassign], "HealthSweepSetTerminals") {
		t.Fatalf("unassigned without a report during the target run: %v", ops[before:])
	}
	release := slices.Index(ops, "SetWorkerLeaveAlone(false)")
	if release < unassign || w.platform.held {
		t.Fatalf("the hold must be cleared, after the unassign: %v", ops)
	}
	for _, key := range w.platform.sentKeys {
		if key != "Bearer hdr_app_joinedhostkey" {
			t.Fatalf("a report was not sent with the host key")
		}
	}
	// The source's binding goes with the takeover, so a later move back onto
	// this host finds nothing its poller would relaunch.
	if _, err := os.Stat(w.source.binding()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the source binding stayed: %v", err)
	}
	if len(w.procs.launched) != 1 || w.procs.launched[0].Dir != w.target.tree || !strings.Contains(out, `"sessionId": "s1"`) || !strings.Contains(out, `"launched": true`) {
		t.Fatalf("launched %v out %s", w.procs.launched, out)
	}
}

// With no source run reporting, the target removes nothing and launches nothing.
func TestHostMoveBackNeverUnassignsWithoutTheSourceReport3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.assigned["m1"], w.platform.held, w.procs.agents = true, true, 0
	_, err := w.run("--config", w.target.config, "--receipt", backReceipt(), "--report-timeout", "20ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || !strings.Contains(err.Error(), "a source run without --config reports") || len(w.platform.writes()) != 0 || len(w.procs.launched) != 0 {
		t.Fatalf("err %v writes %v", err, w.platform.writes())
	}
}

// A mark a person had set is theirs: neither run changes it.
func TestHostMoveBackKeepsAPersonsLeaveAlone3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.held, w.platform.heldReason = true, "I am working on it"
	_, err := w.run("--config", "", "--yes")
	if exitcode.FromError(err) != exitcode.Usage {
		t.Fatalf("an empty --config is an unset variable, not a joined host: %v", err)
	}
	_, err = w.run("--report-for", "20ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || len(w.procs.stopped) != 1 {
		t.Fatalf("err %v stopped %v", err, w.procs.stopped)
	}
	if got := strings.Join(w.platform.writes(), " "); got != "TeamHostAssignWithProfile" || !w.platform.held {
		t.Fatalf("writes = %q", got)
	}

	// The target half, against that mark.
	// The fake server may still be answering the source run's last requests.
	w.platform.mu.Lock()
	w.platform.assigned["m1"] = true
	w.platform.ops = nil
	w.platform.mu.Unlock()
	reportAsSource(t, w)
	w.procs.bindAs = func() { w.target.bind(t) }
	if _, err := w.run("--config", w.target.config, "--receipt", backReceipt(), "--yes"); err != nil {
		t.Fatalf("%v (%v)", err, w.ops())
	}
	if got := strings.Join(w.platform.writes(), " "); got != "TeamHostUnassign" || w.platform.heldReason != "I am working on it" || !w.platform.held {
		t.Fatalf("writes = %q held %t %q", got, w.platform.held, w.platform.heldReason)
	}
}

// reportAsSource stands in for a still-running source run.
func reportAsSource(t *testing.T, w *backWorld) {
	t.Helper()
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			case <-time.After(time.Millisecond):
				w.platform.mu.Lock()
				if w.platform.assigned["orca1"] {
					w.platform.sent++
					w.platform.storedAt = time.Now().UTC()
				}
				w.platform.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() { close(done); <-stopped })
}

// A target run that failed after the unassign finishes when run again: the
// source can report no more, so the accepted proof is kept on the target.
func TestHostMoveBackRepeatsAfterAFailedLaunch3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.assigned["m1"], w.platform.held, w.procs.agents = true, true, 0
	w.platform.heldReason = backHoldReason("orca1", "s1")
	reportAsSource(t, w)
	receipt := backReceipt()
	launch := hostMoveLaunch
	hostMoveLaunch = func(context.Context, *hostpoller.Config, hostpoller.OrcaLaunchSpec) error {
		return errors.New("orca refused")
	}
	if _, err := w.run("--config", w.target.config, "--receipt", receipt, "--yes"); exitcode.FromError(err) != exitcode.Error {
		t.Fatalf("err %v (%v)", err, w.ops())
	}
	if w.platform.assigned["orca1"] || w.platform.held {
		t.Fatalf("assigned %v held %t", w.platform.assigned, w.platform.held)
	}
	hostMoveLaunch = launch
	w.procs.bindAs = func() { w.target.bind(t) }
	w.platform.ops = nil
	if _, err := w.run("--config", w.target.config, "--receipt", receipt, "--yes"); err != nil {
		t.Fatalf("again: %v (%v)", err, w.ops())
	}
	if len(w.platform.writes()) != 0 || len(w.procs.launched) != 1 {
		t.Fatalf("writes %v launched %d", w.platform.writes(), len(w.procs.launched))
	}
}

// Another receipt, or a source unassigned by something else, is not that proof.
func TestHostMoveBackNeedsItsOwnProofOnceUnassigned3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.assigned, w.procs.agents = map[string]bool{"m1": true}, 0
	_, err := w.run("--config", w.target.config, "--receipt", backReceipt(), "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || len(w.procs.launched) != 0 || len(w.platform.writes()) != 0 {
		t.Fatalf("err %v writes %v", err, w.platform.writes())
	}
}

func TestHostMoveBackRefusesBeforeAnyWrite3790(t *testing.T) {
	for name, tc := range map[string]struct {
		arrange func(*testing.T, *backWorld)
		args    []string
		code    int
		says    string
	}{
		"staffing source HOST": {arrange: func(_ *testing.T, w *backWorld) { w.platform.source = "HOST" }, code: exitcode.Conflict, says: "not SERVER"},
		"no host credential": {arrange: func(t *testing.T, _ *backWorld) {
			path, err := hostcred.Path()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}, code: exitcode.NotFound, says: "host credential"},
		"not the source machine": {arrange: func(t *testing.T, w *backWorld) {
			if err := os.Remove(filepath.Join(w.source.tree, ".git", "hadron-team-session.json")); err != nil {
				t.Fatal(err)
			}
		}, code: exitcode.NotFound, says: "not the host it runs on"},
		"not in the source registration": {arrange: func(_ *testing.T, w *backWorld) { w.platform.unlisted = true }, code: exitcode.Conflict, says: "registration"},
		"host key refused":               {arrange: func(_ *testing.T, w *backWorld) { w.platform.refuseHostKey = true }, code: exitcode.AuthRequired, says: "stored key"},
		"credential for another App": {arrange: func(t *testing.T, w *backWorld) {
			putJoinedCredential(t, w.url, "app2")
		}, code: exitcode.NotFound, says: "host credential"},
		"credential for another server": {arrange: func(t *testing.T, _ *backWorld) {
			putJoinedCredential(t, "https://other.example.com", "app1")
		}, code: exitcode.NotFound, says: "host credential"},
		"credential for another host": {arrange: func(t *testing.T, w *backWorld) {
			putCredential(t, w.url, "app1", "m1")
		}, code: exitcode.NotFound, says: "host credential"},
		"--from-workdir": {args: []string{"--from-workdir", "repo/iris"}, code: exitcode.Usage, says: "--from-workdir"},
		"--report-for 0": {args: []string{"--report-for", "0s"}, code: exitcode.Usage, says: "--report-for"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBackWorld(t)
			if tc.arrange != nil {
				tc.arrange(t, w)
			}
			_, err := w.run(append([]string{"--yes"}, tc.args...)...)
			if err == nil || exitcode.FromError(err) != tc.code || !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("exit %d err %v", exitcode.FromError(err), err)
			}
			if len(w.platform.writes()) != 0 || len(w.procs.stopped) != 0 {
				t.Fatalf("wrote %v, stopped %v", w.platform.writes(), w.procs.stopped)
			}
		})
	}
}

// --report-for belongs to the run that reports: a source with no --config.
func TestHostMoveBackRefusesReportForElsewhere3790(t *testing.T) {
	w := newBackWorld(t)
	for _, args := range [][]string{
		{"--config", w.source.config, "--report-for", "1m", "--yes"},
		{"--config", w.target.config, "--receipt", backReceipt(), "--report-for", "1m", "--yes"},
		// A target run without --config (hadron-cli#3903) does not report either.
		{"--receipt", backReceipt(), "--report-for", "1m", "--yes"},
	} {
		if _, err := w.run(args...); exitcode.FromError(err) != exitcode.Usage {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if len(w.ops()) != 0 {
		t.Fatalf("asked %v", w.ops())
	}
}

// A run that fails before the agent is stopped leaves no mark behind.
func TestHostMoveBackReleasesItsHoldWhenNothingWasStopped3790(t *testing.T) {
	w := newBackWorld(t)
	idle, busy := &fakeOrcaRunner{tree: w.source.tree, screen: stepIdle}, &fakeOrcaRunner{tree: w.source.tree, screen: stepBusy}
	orcaRunner = func(string) orcaterm.Runner {
		return func(ctx context.Context, argv []string) orcaterm.Result {
			w.platform.mu.Lock()
			held := w.platform.held
			w.platform.mu.Unlock()
			if held {
				return busy.run(ctx, argv)
			}
			return idle.run(ctx, argv)
		}
	}
	_, err := w.run("--idle-timeout", "50ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || len(w.procs.stopped) != 0 {
		t.Fatalf("err %v stopped %v", err, w.procs.stopped)
	}
	if got, want := strings.Join(w.platform.writes(), " "), "SetWorkerLeaveAlone(true) TeamHostAssignWithProfile TeamHostUnassign SetWorkerLeaveAlone(false)"; got != want {
		t.Fatalf("writes = %q, want %q", got, want)
	}
	// The target's assignment is undone before the hold goes, so neither host
	// can relaunch beside the agent still running here.
	if w.platform.assigned["m1"] || !w.platform.assigned["orca1"] {
		t.Fatalf("assigned %v", w.platform.assigned)
	}
}

func (m moveMachine) binding() string {
	return filepath.Join(m.tree, ".git", "hadron-team-session.json")
}

// wantUndo is what every source run that ends early must say: the hold, and the
// two commands that give the worker back, the target's assignment first.
func wantUndo(t *testing.T, err error) {
	t.Helper()
	msg := err.Error()
	unassign := strings.Index(msg, "team host unassign wkr1 --host m1")
	off := strings.Index(msg, "team worker leave-alone wkr1 --off")
	if !strings.Contains(msg, "marked leave-alone") || unassign < 0 || off < unassign {
		t.Fatalf("no hold and undo steps in: %s", msg)
	}
}

func TestHostMoveBackSourceThatEndsEarlySaysHowToUndo3790(t *testing.T) {
	w := newBackWorld(t)
	out, err := w.run("--report-for", "20ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict {
		t.Fatalf("err %v", err)
	}
	wantUndo(t, err)
	if strings.Contains(out+err.Error(), "hdr_app_joinedhostkey") {
		t.Fatal("the host key was printed")
	}
	// "run this again" is a step it offers, so it has to work.
	out, err = w.run("--report-for", "20ms", "--yes")
	if !strings.Contains(out, `"sourceAssigned": true`) {
		t.Fatalf("the repeat run printed no receipt: %v (%v)", err, w.ops())
	}
}

// An interrupt, as Ctrl-C sends it, ends the run with the same instructions.
func TestHostMoveBackSourceInterruptedSaysHowToUndo3790(t *testing.T) {
	w := newBackWorld(t)
	receiptPath := filepath.Join(t.TempDir(), "r.json")
	done := make(chan error, 1)
	go func() {
		_, err := w.run("--receipt-out", receiptPath, "--report-for", "5s", "--yes")
		done <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		w.platform.mu.Lock()
		sent := w.platform.sent
		w.platform.mu.Unlock()
		if sent > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no report: %v", w.ops())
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
	if exitcode.FromError(err) != exitcode.Cancelled {
		t.Fatalf("err %v", err)
	}
	wantUndo(t, err)
}

// A report that crosses with the unassign is the normal end; any other refusal
// stops the run.
func TestHostMoveBackReportRefusals3790(t *testing.T) {
	for name, tc := range map[string]struct {
		code    string
		crossed bool
		want    int
	}{
		"crossed with the unassign":    {"WORKER_NOT_FOUND", true, exitcode.OK},
		"not found while still listed": {"WORKER_NOT_FOUND", false, exitcode.Conflict},
		"another refusal":              {"TERMINAL_REPORT_STALE", false, exitcode.Conflict},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBackWorld(t)
			w.platform.refuseCode, w.platform.crossed = tc.code, tc.crossed
			start := time.Now()
			_, err := w.run("--report-for", "5s", "--yes")
			if got := exitcode.FromError(err); got != tc.want || time.Since(start) > 3*time.Second {
				t.Fatalf("exit %d after %s: %v", got, time.Since(start), err)
			}
			if err != nil {
				wantUndo(t, err)
				if !strings.Contains(err.Error(), tc.code) {
					t.Fatalf("the code is not named: %v", err)
				}
			}
		})
	}
}

// A mark whose reply was lost is still ours to take off: nothing else has
// happened yet.
func TestHostMoveBackUndoesAMarkWhoseReplyWasLost3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.lostMarkReply = true
	if _, err := w.run("--yes"); err == nil {
		t.Fatal("no error")
	}
	if got, want := strings.Join(w.platform.writes(), " "), "SetWorkerLeaveAlone(true) SetWorkerLeaveAlone(false)"; got != want || w.platform.held || len(w.procs.stopped) != 0 {
		t.Fatalf("writes = %q held %t stopped %v", got, w.platform.held, w.procs.stopped)
	}
}

// The target removes the source assignment only while the source is held and
// its own worktree is still empty, before the wait for the report and after it.
func TestHostMoveBackTargetRechecksBeforeItUnassigns3790(t *testing.T) {
	for name, tc := range map[string]struct {
		arrange func(*backWorld)
		says    string
		reads   bool // whether it got as far as reading the source's report
	}{
		"not held": {arrange: func(w *backWorld) { w.platform.held = false }, says: "leave-alone"},
		"released during the wait": {arrange: func(w *backWorld) {
			w.platform.onTerminalRead = func() { w.platform.held = false }
		}, says: "leave-alone", reads: true},
		"an agent appeared during the wait": {arrange: func(w *backWorld) {
			w.platform.onTerminalRead = func() { w.procs.agents = 1 }
		}, says: "appeared", reads: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBackWorld(t)
			w.platform.assigned["m1"], w.platform.held, w.procs.agents = true, true, 0
			tc.arrange(w)
			reportAsSource(t, w)
			_, err := w.run("--config", w.target.config, "--receipt", backReceipt(), "--yes")
			if exitcode.FromError(err) != exitcode.Conflict || !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("err %v", err)
			}
			if len(w.platform.writes()) != 0 || len(w.procs.launched) != 0 || slices.Contains(w.ops(), "GetWorkerTerminal") != tc.reads {
				t.Fatalf("writes %v launched %d ops %v", w.platform.writes(), len(w.procs.launched), w.ops())
			}
		})
	}
}

// If the platform still runs a held worker on the source, nothing is stopped.
func TestHostMoveBackStopsNothingWhileThePlatformStillRunsIt3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.ignoresHold = true
	_, err := w.run("--report-for", "20ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || !strings.Contains(err.Error(), "despite the hold") || len(w.procs.stopped) != 0 {
		t.Fatalf("err %v stopped %v", err, w.procs.stopped)
	}
	if got, want := strings.Join(w.platform.writes(), " "), "SetWorkerLeaveAlone(true) TeamHostAssignWithProfile TeamHostUnassign SetWorkerLeaveAlone(false)"; got != want {
		t.Fatalf("writes = %q, want %q", got, want)
	}
}

// putJoinedCredential replaces the stored credential with one for this server
// and App.
func putJoinedCredential(t *testing.T, server, appID string) {
	t.Helper()
	putCredential(t, server, appID, "orca1")
}

func putCredential(t *testing.T, server, appID, hostID string) {
	t.Helper()
	path, err := hostcred.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	store, err := hostcred.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Unlock()
	if err := store.Put(hostcred.Entry{Server: server, AppID: appID, HostID: hostID, Key: "hdr_app_joinedhostkey"}); err != nil {
		t.Fatal(err)
	}
}

// An agent that comes back while the source run reports ends the reporting: the
// target must not resume beside it.
func TestHostMoveBackStopsReportingWhenAnAgentReturns3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.onReport = func() { w.procs.agents = 1 }
	_, err := w.run("--report-for", "5s", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || !strings.Contains(err.Error(), "runs in the source worktree again") {
		t.Fatalf("err %v", err)
	}
	wantUndo(t, err)
}

func TestHostMoveBackTargetNeedsStaffingSourceServer3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.source, w.platform.assigned["m1"], w.platform.held, w.procs.agents = "HOST", true, true, 0
	reportAsSource(t, w)
	_, err := w.run("--config", w.target.config, "--receipt", backReceipt(), "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || !strings.Contains(err.Error(), "not SERVER") || len(w.platform.writes()) != 0 {
		t.Fatalf("err %v writes %v", err, w.platform.writes())
	}
}

// The two receipt shapes are told apart by version, so neither is read as the
// other.
func TestHostMoveBackRefusesAReceiptOfTheWrongVersion3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.assigned["m1"] = true
	receipt := strings.Replace(backReceipt(), `"version":2`, `"version":1`, 1)
	_, err := w.run("--config", w.target.config, "--receipt", receipt, "--yes")
	if exitcode.FromError(err) != exitcode.Usage || len(w.platform.writes()) != 0 {
		t.Fatalf("err %v", err)
	}
}

type refusingWriter struct{}

func (refusingWriter) Write([]byte) (int, error) { return 0, errors.New("output closed") }

// A receipt that cannot be printed ends the run before it reports anything, so
// it says what it left, like every other early end.
func TestHostMoveBackSourceWhoseOutputFailsSaysHowToUndo3790(t *testing.T) {
	for name, text := range map[string]bool{"json": false, "text": true} {
		t.Run(name, func(t *testing.T) {
			w := newBackWorld(t)
			w.text = text
			streams, out, _ := output.Test()
			streams.Out = refusingWriter{}
			_, err := w.runWith(streams, out, "--report-for", "20ms", "--yes")
			if err == nil || !strings.Contains(err.Error(), "output closed") || len(w.procs.stopped) != 1 {
				t.Fatalf("err %v stopped %v", err, w.procs.stopped)
			}
			wantUndo(t, err)
		})
	}
}

// The commands a source run prints work from a shell with no binding: each
// names the App and the server.
func TestHostMoveBackCommandsNameTheAppAndServer3790(t *testing.T) {
	w := newBackWorld(t)
	w.text = true
	out, err := w.run("--report-for", "20ms", "--yes")
	if err == nil {
		t.Fatal("no error")
	}
	// The App is the worker's and the server the credential's, not as typed.
	scope := " --app app1 --server " + cmdutil.ShellQuote(w.url)
	for _, want := range []string{
		"team host unassign wkr1 --host m1" + scope,
		"team worker leave-alone wkr1 --off" + scope,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in: %v", want, err)
		}
	}
	if want := "team host move wkr1 --from orca1 --to m1" + scope + " --config host.yaml --receipt "; !strings.Contains(out, want) {
		t.Errorf("missing %q in: %s", want, out)
	}
}

// A target assignment an earlier attempt made is not this attempt's to undo,
// and with it in place the hold stays too.
func TestHostMoveBackKeepsATargetAssignmentItDidNotMake3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.assigned["m1"] = true
	idle, busy := &fakeOrcaRunner{tree: w.source.tree, screen: stepIdle}, &fakeOrcaRunner{tree: w.source.tree, screen: stepBusy}
	orcaRunner = func(string) orcaterm.Runner {
		return func(ctx context.Context, argv []string) orcaterm.Result {
			w.platform.mu.Lock()
			held := w.platform.held
			w.platform.mu.Unlock()
			if held {
				return busy.run(ctx, argv)
			}
			return idle.run(ctx, argv)
		}
	}
	_, err := w.run("--idle-timeout", "50ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || len(w.procs.stopped) != 0 {
		t.Fatalf("err %v stopped %v", err, w.procs.stopped)
	}
	wantUndo(t, err)
	// Nothing of the target's is written, its settings included (hadron-cli#3828).
	if got, want := strings.Join(w.platform.writes(), " "), "SetWorkerLeaveAlone(true)"; got != want || !w.platform.assigned["m1"] || !w.platform.held {
		t.Fatalf("writes = %q, want %q", got, want)
	}
}

// --report-for bounds the reporting: neither the pause between reports nor a
// request that never answers outlasts it.
func TestHostMoveBackReportForIsABound3790(t *testing.T) {
	for name, arrange := range map[string]func(*backWorld){
		"a long pause":       func(*backWorld) { hostMoveReportEvery = time.Hour },
		"an unanswered call": func(w *backWorld) { w.platform.hangReport = true },
	} {
		t.Run(name, func(t *testing.T) {
			w := newBackWorld(t)
			arrange(w)
			done := make(chan error, 1)
			go func() {
				_, err := w.run("--report-for", "200ms", "--yes")
				done <- err
			}()
			select {
			case err := <-done:
				if exitcode.FromError(err) != exitcode.Conflict || !strings.Contains(err.Error(), "within 200ms") {
					t.Fatalf("err %v", err)
				}
				wantUndo(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("still running well after --report-for")
			}
		})
	}
}

// A report stored before the target run began proves nothing about now.
func TestHostMoveBackNeedsAReportStoredAfterItBegan3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.assigned["m1"], w.platform.held, w.procs.agents = true, true, 0
	w.platform.sent, w.platform.storedAt = 1, time.Now().UTC().Add(-time.Second)
	_, err := w.run("--config", w.target.config, "--receipt", backReceipt(), "--report-timeout", "20ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || len(w.platform.writes()) != 0 || len(w.procs.launched) != 0 {
		t.Fatalf("err %v writes %v", err, w.platform.writes())
	}
}

// The credential has to be for the server this run uses, not only its host: the
// printed commands name one server.
func TestHostMoveBackNeedsTheCredentialOfThisServer3790(t *testing.T) {
	w := newBackWorld(t)
	putCredential(t, w.url+"/other", "app1", "orca1")
	_, err := w.run("--yes")
	if exitcode.FromError(err) != exitcode.NotFound || len(w.platform.writes()) != 0 {
		t.Fatalf("err %v writes %v", err, w.platform.writes())
	}
}

// A server URL that carries userinfo or a query is not printed.
func TestHostMoveBackNeverPrintsASecretInTheServerURL3790(t *testing.T) {
	for name, mangle := range map[string]func(string) string{
		"query":    func(u string) string { return u + "?token=hunter2" },
		"userinfo": func(u string) string { return strings.Replace(u, "://", "://me:hunter2@", 1) },
		"fragment": func(u string) string { return u + "/#hunter2" },
	} {
		t.Run(name, func(t *testing.T) {
			w := newBackWorld(t)
			w.url = mangle(w.url)
			putCredential(t, w.url, "app1", "orca1")
			w.text = true
			out, err := w.run("--report-for", "20ms", "--yes")
			if err == nil {
				t.Fatal("no error")
			}
			wantUndo(t, err)
			// A command without --server would act on the default one, so each
			// printed command has a placeholder that fails as it stands.
			const placeholder = " --app app1 --server '<the-server-URL-this-run-used>'"
			all := out + err.Error()
			if strings.Contains(all, "hunter2") {
				t.Fatalf("printed: %s", all)
			}
			for _, want := range []string{
				"team host move wkr1 --from orca1 --to m1" + placeholder,
				"team host unassign wkr1 --host m1" + placeholder,
				"team worker leave-alone wkr1 --off" + placeholder,
			} {
				if !strings.Contains(all, want) {
					t.Errorf("missing %q in: %s", want, all)
				}
			}
		})
	}
}

// A failed assign undoes only what this run may have written: nothing when the
// target already had the worker, the assignment when only its reply was lost.
func TestHostMoveBackFailedAssign3790(t *testing.T) {
	for name, c := range map[string]struct {
		already    bool
		fail, lose int
		writes     string
	}{
		"refused, the target had the worker": {true, 1, 0, "SetWorkerLeaveAlone(true) TeamHostAssignWithProfile"},
		"written, the reply lost": {false, 0, 1,
			"SetWorkerLeaveAlone(true) TeamHostAssignWithProfile TeamHostUnassign SetWorkerLeaveAlone(false)"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBackWorld(t)
			w.platform.assigned["m1"], w.platform.failAssigns, w.platform.loseAssigns = c.already, c.fail, c.lose
			// A target that had the worker is written only where --workdir
			// moves it (hadron-cli#3828).
			if c.already {
				w.platform.rows = map[string]map[string]any{"m1": {"workdir": "repo/old", "family": "claude"}}
			}
			// --report-for bounds a source run that wrongly gets as far as reporting.
			_, err := w.run("--workdir", "repo/iris", "--report-for", "50ms", "--yes")
			if err == nil || len(w.procs.stopped) != 0 {
				t.Fatalf("err %v stopped %v", err, w.procs.stopped)
			}
			if got := strings.Join(w.platform.writes(), " "); got != c.writes || w.platform.assigned["m1"] != c.already || w.platform.held != c.already {
				t.Fatalf("writes = %q, want %q (assigned %v held %t)", got, c.writes, w.platform.assigned, w.platform.held)
			}
		})
	}
}

// The same target run that sees only an old report goes on once a new one is
// stored.
func TestHostMoveBackGoesOnOnceAReportIsStored3790(t *testing.T) {
	w := newBackWorld(t)
	w.platform.assigned["m1"], w.platform.held, w.procs.agents = true, true, 0
	w.platform.heldReason = backHoldReason("orca1", "s1")
	w.platform.sent, w.platform.storedAt = 1, time.Now().UTC().Add(-time.Second)
	// The source reports again only once the target run has read the old
	// report twice: the read it measures "new" from, and one it must pass over.
	// Stored on a timer instead, the fresh one could be there before either
	// (hadron-cli#3828).
	reads, stale := 0, 0
	w.platform.onTerminalRead = func() {
		if reads++; reads == 3 {
			w.platform.sent, w.platform.storedAt = 2, time.Now().UTC()
		}
		if w.platform.sent == 1 {
			stale++
		}
	}
	w.procs.bindAs = func() { w.target.bind(t) }
	if _, err := w.run("--config", w.target.config, "--receipt", backReceipt(), "--yes"); err != nil {
		t.Fatalf("%v (%v)", err, w.ops())
	}
	// Two reads of the old report, then the new one: a run that took the old
	// one stops at two reads.
	if stale != 2 || reads < 3 || len(w.procs.launched) != 1 {
		t.Fatalf("%d reads, %d of the old report, launched %v", reads, stale, w.procs.launched)
	}
}

// cli#3851 item 1: the placeholder rule is urlsec.IsPlain, so a URL holding an
// "@" after a delimiter (a password with an unencoded "/") is not printed. The
// old inline check looked only at userinfo, query and fragment.
func TestAppServerFlagsUsesTheSharedPlainCheck3851(t *testing.T) {
	m := &hostMover{row: gen.WorkerFields{AppId: "app1"}}
	const placeholder = " --app app1 --server '<the-server-URL-this-run-used>'"
	for _, used := range []string{"https://user:123/hunter2@host.example", "https://host.example/p?x=hunter2@h", "https://h.example/#hunter2@h", ""} {
		got := m.appServerFlags(used)
		if got != placeholder {
			t.Errorf("appServerFlags(%q) = %q, want the placeholder", used, got)
		}
	}
	if got := m.appServerFlags("https://host.example"); !strings.Contains(got, "https://host.example") {
		t.Errorf("a plain URL must print: %q", got)
	}
}
