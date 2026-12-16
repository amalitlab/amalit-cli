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

	"github.com/hadron-memory/hadron-cli/internal/cmd/team"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/delivery"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	tp "github.com/hadron-memory/hadron-cli/internal/terminalprobe"
)

// hadron-cli#6368: a host-run worker's own `session reset-context` reads its prompt box first and refuses while a
// person is typing. The "host-run" proof is the real one (the pid exported as HADRON_AGENT_PID is an ancestor of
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
	t.Setenv(team.AgentPIDEnv, strconv.Itoa(os.Getppid()))
	signals := 0
	t.Cleanup(team.SetAgentSignalForTest(func(int) error { signals++; return nil }))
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
	if !strings.Contains(err.Error(), "("+reason+")") || !strings.Contains(err.Error(), "--no-terminal-check") {
		t.Fatalf("the refusal names the reason %q and the override: %v", reason, err)
	}
	if len(rig.calls) != 0 {
		t.Fatalf("a refusal writes nothing, but the server was called: %v", rig.calls)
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
	if err != nil || !strings.Contains(out, `"relaunch": "pending"`) || !strings.Contains(out, `"exit": "signal-pending"`) {
		t.Fatalf("an empty box resets as today: %v\n%s", err, out)
	}
	if len(ot.workers) != 1 || ot.workers[0] != "wkr1" {
		t.Fatalf("the terminal read is for the bound worker wkr1, got %v", ot.workers)
	}
	// The worker's own App comes from its binding, so no --app is needed on a host with several Apps.
	if len(ot.apps) != 1 || ot.apps[0] != "capp100000000000000000000" {
		t.Fatalf("the terminal read is in the binding's App, got %v", ot.apps)
	}
	if ot.reads != 1 || *signals != 1 || len(rig.calls) == 0 {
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

// --no-terminal-check skips the read, and only the read: the pid proof still decides the end.
func TestResetContextNoTerminalCheckSkipsTheRead6368(t *testing.T) {
	bindWorktree(t)
	ot := &ownTerminal{res: input(tp.InputDraft, nil)}
	signals := hostRun(t, ot)
	url, _ := shedServer(t, nil)
	out, err := runResetContext(t, url, "--json", "--no-terminal-check")
	if err != nil || !strings.Contains(out, `"exit": "signal-pending"`) || ot.reads != 0 || *signals != 1 {
		t.Fatalf("with the override the reset runs unread: %v reads %d signals %d\n%s", err, ot.reads, *signals, out)
	}
}

// Not host-run (no variable): unchanged, and no terminal is read.
func TestResetContextNotHostRunReadsNoTerminal6368(t *testing.T) {
	bindWorktree(t)
	t.Setenv(team.AgentPIDEnv, "")
	ot := &ownTerminal{res: input(tp.InputDraft, nil)}
	t.Cleanup(team.SetOwnInputReaderForTest(func(_ context.Context, _ *cmdutil.Factory, worker, app string) (tp.InputResult, error) {
		ot.reads++
		ot.workers = append(ot.workers, worker)
		ot.apps = append(ot.apps, app)
		return ot.res, ot.err
	}))
	url, _ := shedServer(t, nil)
	out, err := runResetContext(t, url, "--json")
	if err != nil || !strings.Contains(out, `"exit": "exit-now"`) || ot.reads != 0 {
		t.Fatalf("not host-run: %v reads %d\n%s", err, ot.reads, out)
	}
}

// A pid that is not an ancestor is not host-run either (the same proof the end uses).
func TestResetContextANonAncestorPidReadsNoTerminal6368(t *testing.T) {
	bindWorktree(t)
	child := exec.Command("sleep", "30") // a live process that is not this command's ancestor
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	t.Setenv(team.AgentPIDEnv, strconv.Itoa(child.Process.Pid))
	signals := 0
	t.Cleanup(team.SetAgentSignalForTest(func(int) error { signals++; return nil }))
	ot := &ownTerminal{res: input(tp.InputDraft, nil)}
	t.Cleanup(team.SetOwnInputReaderForTest(func(_ context.Context, _ *cmdutil.Factory, worker, app string) (tp.InputResult, error) {
		ot.reads++
		ot.workers = append(ot.workers, worker)
		ot.apps = append(ot.apps, app)
		return ot.res, ot.err
	}))
	url, _ := shedServer(t, nil)
	if _, err := runResetContext(t, url, "--json"); err != nil || ot.reads != 0 || signals != 0 {
		t.Fatalf("a non-ancestor pid: %v reads %d signals %d", err, ot.reads, signals)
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

// stubEmptyOwnTerminal is for the child processes of the real-agent tests: the agent is host-run, and its prompt
// box reads empty, so the reset that those tests exercise goes ahead as before.
func stubEmptyOwnTerminal(t *testing.T) {
	t.Helper()
	t.Cleanup(team.SetOwnInputReaderForTest(func(context.Context, *cmdutil.Factory, string, string) (tp.InputResult, error) {
		return input(tp.InputEmpty, nil), nil
	}))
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

// One pin decides the check and the end: a first pin that fails (a transient error) leaves the command unpinned, so
// it neither reads a terminal nor signals, and a later pin that would have succeeded is never asked for.
func TestResetContextPinsOnceSoAFailedPinNeverSignals6368(t *testing.T) {
	bindWorktree(t)
	ot := &ownTerminal{res: input(tp.InputDraft, nil)}
	signals := hostRun(t, ot)
	calls, restore := team.SetPinFailsFirstForTest()
	t.Cleanup(restore)
	url, _ := shedServer(t, nil)
	out, err := runResetContext(t, url, "--json")
	if err != nil || !strings.Contains(out, `"exit": "exit-now"`) {
		t.Fatalf("an unpinned reset asks the agent to exit itself: %v\n%s", err, out)
	}
	if *calls != 1 || *signals != 0 || ot.reads != 0 {
		t.Fatalf("pins asked %d, signals %d, reads %d: a signal must never follow an unverified pin", *calls, *signals, ot.reads)
	}
}

// A command instance run twice never signals through the first run's closed pin: the second run's pin fails, so it
// is unpinned and ends nothing.
func TestResetContextReusedCommandNeverReusesAClosedPin6368(t *testing.T) {
	bindWorktree(t)
	ot := &ownTerminal{res: input(tp.InputEmpty, nil)}
	signals := hostRun(t, ot)
	url, _ := shedServer(t, nil)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	run := func() error {
		out.Reset()
		root.SetArgs([]string{"team", "session", "reset-context", "--server", url, "--json"})
		return root.Execute()
	}
	if err := run(); err != nil || *signals != 1 {
		t.Fatalf("first run: %v signals %d", err, *signals)
	}
	t.Setenv(team.AgentPIDEnv, "") // the second run is not host-run: its pin fails
	if err := run(); err != nil || *signals != 1 || !strings.Contains(out.String(), `"exit": "exit-now"`) {
		t.Fatalf("second run must not signal through a stale pin: %v signals %d\n%s", err, *signals, out.String())
	}
}

// --no-terminal-check is for one run: a reused command instance's next, normal run reads the terminal again.
func TestResetContextOverrideDoesNotOutliveItsRun6368(t *testing.T) {
	bindWorktree(t)
	ot := &ownTerminal{res: input(tp.InputDraft, nil)}
	signals := hostRun(t, ot)
	url, _ := shedServer(t, nil)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	run := func(args ...string) error {
		root.SetArgs(append([]string{"team", "session", "reset-context", "--server", url, "--json"}, args...))
		return root.Execute()
	}
	if err := run("--no-terminal-check"); err != nil || ot.reads != 0 || *signals != 1 {
		t.Fatalf("override run: %v reads %d signals %d", err, ot.reads, *signals)
	}
	err := run()
	if err == nil || exitCodeFor(err) != exitcode.Conflict || ot.reads != 1 || *signals != 1 {
		t.Fatalf("the next, normal run must read the terminal and refuse the draft: %v reads %d signals %d", err, ot.reads, *signals)
	}
}

// The override is cleared on EVERY way out of a run, early returns included: an override run that returns before
// the check (--print-prompt, or a refused note file) must not leave the next, normal run unchecked.
func TestResetContextOverrideClearedOnEarlyReturns6368(t *testing.T) {
	for name, early := range map[string][]string{
		"print-prompt":     {"--print-prompt"},
		"unreadable note":  {"--note-file", "/nonexistent/note.md"},
		"empty transcript": {"--transcript", ""},
		"refused claim":    {"--authored-reason", " "},
	} {
		t.Run(name, func(t *testing.T) {
			bindWorktree(t)
			ot := &ownTerminal{res: input(tp.InputDraft, nil)}
			signals := hostRun(t, ot)
			url, _ := shedServer(t, nil)
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			run := func(args ...string) error {
				root.SetArgs(append([]string{"team", "session", "reset-context", "--server", url, "--json"}, args...))
				return root.Execute()
			}
			_ = run(append([]string{"--no-terminal-check"}, early...)...) // returns early; may error
			if *signals != 0 {
				t.Fatalf("the early return must end nothing, signals %d", *signals)
			}
			// cobra keeps every flag's value between runs of one instance, so the normal run sets the early run's
			// own flags back explicitly: only the override is left to the code under test.
			note := filepath.Join(t.TempDir(), "note.md")
			if werr := os.WriteFile(note, []byte("n"), 0o600); werr != nil {
				t.Fatal(werr)
			}
			err := run("--print-prompt=false", "--note-file", note, "--transcript", note, "--authored-with", "none", "--authored-reason", "r")
			if err == nil || exitCodeFor(err) != exitcode.Conflict || ot.reads != 1 || *signals != 0 {
				t.Fatalf("the next, normal run must read the terminal and refuse the draft: %v reads %d signals %d", err, ot.reads, *signals)
			}
		})
	}
}

// Ways out BEFORE RunE count too: a flag that fails to parse, or a stray argument, after --no-terminal-check must
// not leave the override set for the next, normal run of a reused instance.
func TestResetContextOverrideClearedOnParseAndArgErrors6368(t *testing.T) {
	for name, bad := range map[string][]string{
		"unknown flag": {"--no-such-flag"},
		"stray arg":    {"stray"},
		"help":         {"--help"},
	} {
		t.Run(name, func(t *testing.T) {
			bindWorktree(t)
			ot := &ownTerminal{res: input(tp.InputDraft, nil)}
			signals := hostRun(t, ot)
			url, _ := shedServer(t, nil)
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			run := func(args ...string) error {
				root.SetArgs(append([]string{"team", "session", "reset-context", "--server", url, "--json"}, args...))
				return root.Execute()
			}
			err := run(append([]string{"--no-terminal-check"}, bad...)...)
			if name == "help" {
				if err != nil {
					t.Fatalf("--help succeeds, got %v", err)
				}
			} else if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("the bad invocation is a usage error (exit 2), got %v", err)
			}
			// cobra keeps the help flag set after a successful help, so the normal run sets it back.
			err = run("--help=false")
			if err == nil || exitCodeFor(err) != exitcode.Conflict || ot.reads != 1 || *signals != 0 {
				t.Fatalf("the next, normal run must read the terminal and refuse the draft: %v reads %d signals %d", err, ot.reads, *signals)
			}
		})
	}
}
