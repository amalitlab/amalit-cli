//go:build linux

package cmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

// hadron-cli#6368: a host-run worker's own `session reset-context` reads its prompt box first and refuses while a
// person is typing. The "host-run" proof is the real one (the pid exported as AMALIT_AGENT_PID is an ancestor of
// the command): the test pins its own parent and stubs the signal, so nothing is ever ended.

type ownTerminal struct {
	res     tp.InputResult
	err     error
	reads   int
	workers []string // the worker id each read was made for
	apps    []string // the App each read was made in
}

// hostRun makes this test a host-run worker whose terminal reads as ot says. It returns the signals sent.
func hostRun(t *testing.T, ot *ownTerminal) *int {
	t.Helper()
	// a disposable stub, never a real ancestor: a regression that signals this pid must not reach the test runner
	stub := exec.Command("sleep", "60")
	if err := stub.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stub.Process.Kill(); _ = stub.Wait() })
	t.Setenv(team.AgentPIDEnv, strconv.Itoa(stub.Process.Pid))
	t.Setenv(team.OrcaTerminalHandleEnv, "term_c")
	signals := 0 // a reset signals nothing any more (hadron-cli#4418); the count stays so the refusals still pin it
	t.Cleanup(team.SetClearHelperStarterForTest(func(string, string) error { return nil }))
	t.Cleanup(team.SetOwnInputReaderForTest(func(_ context.Context, _ *cmdutil.Factory, worker, app string) (tp.InputResult, error) {
		ot.reads++
		ot.workers = append(ot.workers, worker)
		ot.apps = append(ot.apps, app)
		return ot.res, ot.err
	}))
	return &signals
}

func input(in tp.Input, reason *tp.Reason) tp.InputResult {
	return tp.InputResult{Contract: tp.InputContract, Input: in, Reason: reason}
}

func reasonOf(r tp.Reason) *tp.Reason { return &r }

// refused asserts the refusal: exit 5, the reason and the override named, and nothing written or ended.
func refused(t *testing.T, err error, rig *shedRig, signals *int, reason string) {
	t.Helper()
	if err == nil || exitCodeFor(err) != exitcode.Conflict {
		t.Fatalf("want a refusal (exit 5), got %v", err)
	}
	if !strings.Contains(err.Error(), "("+reason+")") {
		t.Fatalf("the refusal names the reason %q: %v", reason, err)
	}
	// With no terminal to type into, the override cannot help (#4418), so only the other reasons name it.
	noTerminal := reason == "no_terminal" || reason == "orca_unreachable" || reason == "no_binding" || reason == "unsupported"
	if !noTerminal && !strings.Contains(err.Error(), "--no-terminal-check") {
		t.Fatalf("the refusal names the override for %q: %v", reason, err)
	}
	if calls := writesOnly(rig.calls); len(calls) != 0 {
		t.Fatalf("a refusal writes nothing, but the server was called: %v", calls)
	}
	if _, serr := os.Stat(filepath.Join(os.Getenv(team.GitDirEnv), delivery.RelaunchStampFile)); !os.IsNotExist(serr) {
		t.Fatalf("a refusal writes no relaunch stamp (stat: %v)", serr)
	}
	if *signals != 0 {
		t.Fatalf("a refusal ends nothing, but the agent was signalled %d times", *signals)
	}
}

func TestResetContextRefusesWhileADraftIsInTheBox6368(t *testing.T) {
	bindWorktree(t)
	ot := &ownTerminal{res: input(tp.InputDraft, nil)}
	signals := hostRun(t, ot)
	url, rig := shedServer(t, nil)
	_, err := runResetContext(t, url, "--json")
	refused(t, err, rig, signals, "draft")
}

func TestResetContextRefusesAnOpenMenu6368(t *testing.T) {
	bindWorktree(t)
	ot := &ownTerminal{res: input(tp.InputMenu, nil)}
	signals := hostRun(t, ot)
	url, rig := shedServer(t, nil)
	_, err := runResetContext(t, url, "--json")
	refused(t, err, rig, signals, "menu_or_question")
}

// The ordinary self-reset: the screen is busy (the worker runs the command mid-turn) but the box is empty.
func TestResetContextGoesAheadOnAnEmptyBox6368(t *testing.T) {
	bindWorktree(t)
	ot := &ownTerminal{res: input(tp.InputEmpty, nil)}
	signals := hostRun(t, ot)
	url, rig := shedServer(t, nil)
	out, err := runResetContext(t, url, "--json")
	if err != nil || !strings.Contains(out, `"relaunch": "none"`) || !strings.Contains(out, `"exit": "clear-pending"`) {
		t.Fatalf("an empty box resets by the clear: %v\n%s", err, out)
	}
	// The terminal the environment names is the one read (and cleared), so no lookup by worker is needed.
	if len(ot.workers) != 1 || ot.workers[0] != "term_c" {
		t.Fatalf("the terminal read is for the handle the environment names, got %v", ot.workers)
	}
	if ot.reads != 1 || *signals != 0 || len(rig.calls) == 0 {
		t.Fatalf("reads %d, signals %d, calls %v", ot.reads, *signals, rig.calls)
	}
}

// Fail closed: a screen the probe cannot read, no terminal for this worker, or an Orca that does not answer.
func TestResetContextRefusesWhenTheScreenCannotBeRead6368(t *testing.T) {
	for name, c := range map[string]struct {
		res    tp.InputResult
		err    error
		reason string
	}{
		"no screen":             {input(tp.InputUnknown, reasonOf(tp.NoScreen)), nil, "no_screen"},
		"unrecognized":          {input(tp.InputUnknown, reasonOf(tp.Unrecognized)), nil, "unrecognized"},
		"several terminals":     {input(tp.InputUnknown, reasonOf(tp.MultipleTerminals)), nil, "multiple_terminals"},
		"rate limited":          {input(tp.InputUnknown, reasonOf(tp.RateLimited)), nil, "rate_limited"},
		"unknown, no reason":    {input(tp.InputUnknown, nil), nil, "unrecognized"},
		"unknown, empty reason": {input(tp.InputUnknown, reasonOf("")), nil, "unrecognized"},
		"no terminal found":     {tp.InputResult{}, exitcode.Newf(exitcode.NotFound, "no such worker or terminal"), "no_terminal"},
		"orca not answering":    {tp.InputResult{}, exitcode.Newf(exitcode.OrcaUnreachable, "Orca is not reachable"), "orca_unreachable"},
	} {
		t.Run(name, func(t *testing.T) {
			bindWorktree(t)
			ot := &ownTerminal{res: c.res, err: c.err}
			signals := hostRun(t, ot)
			url, rig := shedServer(t, nil)
			_, err := runResetContext(t, url, "--json")
			refused(t, err, rig, signals, c.reason)
		})
	}
}

// --no-terminal-check skips the read of the box: nothing is read when the environment names the terminal.
func TestResetContextNoTerminalCheckSkipsTheRead6368(t *testing.T) {
	bindWorktree(t)
	ot := &ownTerminal{res: input(tp.InputDraft, nil)}
	signals := hostRun(t, ot)
	url, _ := shedServer(t, nil)
	out, err := runResetContext(t, url, "--json", "--no-terminal-check")
	if err != nil || !strings.Contains(out, `"exit": "clear-pending"`) || ot.reads != 0 || *signals != 0 {
		t.Fatalf("with the override the reset runs unread: %v reads %d signals %d\n%s", err, ot.reads, *signals, out)
	}
}

// --print-prompt writes nothing and ends nothing, so it never reads a terminal.
func TestResetContextPrintPromptReadsNoTerminal6368(t *testing.T) {
	bindWorktree(t)
	ot := &ownTerminal{res: input(tp.InputDraft, nil)}
	signals := hostRun(t, ot)
	url, _ := shedServer(t, nil)
	if _, err := runResetContext(t, url, "--print-prompt"); err != nil || ot.reads != 0 || *signals != 0 {
		t.Fatalf("print-prompt: %v reads %d signals %d", err, ot.reads, *signals)
	}
}

// `session shed` ends no agent and is unchanged: no terminal read, no refusal.
func TestShedReadsNoTerminal6368(t *testing.T) {
	bindWorktree(t)
	ot := &ownTerminal{res: input(tp.InputDraft, nil)}
	hostRun(t, ot)
	url, _ := shedServer(t, nil)
	if _, _, err := runShed(t, url, "--json"); err != nil || ot.reads != 0 {
		t.Fatalf("shed: %v reads %d", err, ot.reads)
	}
}

// A host-run worker whose binding cannot be read fails closed: nothing is read, written or ended.
func TestResetContextRefusesWhenTheBindingCannotBeRead6368(t *testing.T) {
	ot := &ownTerminal{res: input(tp.InputEmpty, nil)}
	signals := hostRun(t, ot)
	t.Setenv(team.GitDirEnv, t.TempDir()) // a git dir with no binding file
	url, rig := shedServer(t, nil)
	_, err := runResetContext(t, url, "--json")
	refused(t, err, rig, signals, "no_binding")
	if ot.reads != 0 {
		t.Fatalf("no worker to read for, but the terminal was read %d times", ot.reads)
	}
}

// writesOnly drops the two calls cli#4578's refusal notice makes (who the worker reports to, and the one team-chat post
// for a refusal waiting cannot cure): a refusal still writes no node, claim or stamp.
func writesOnly(calls []string) []string {
	var out []string
	for _, c := range calls {
		if c != "GetWorker" && c != "CreateTeamChatMessage" {
			out = append(out, c)
		}
	}
	return out
}
