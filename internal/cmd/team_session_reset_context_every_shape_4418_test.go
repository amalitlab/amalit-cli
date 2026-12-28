//go:build !windows

package cmd

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

// hadron-cli#4418 (cor:agt:050:27 part 3, Decided 2026-12-19): `session reset-context` resets by the in-process
// clear for EVERY shape whose terminal can be typed into, and never ends or relaunches the agent. The agent's pid
// proof is no precondition, and a host's exit helper is no alternative. A shape with no typeable terminal refuses
// before anything is written, and says why. Each row of the launch-shape matrix is a case below.

// shape4418 is one row of the matrix, as the command sees it: the environment, the exit helper a host configured,
// and where the terminal read finds the worker's terminal.
type shape4418 struct {
	name string
	pid  bool   // AMALIT_AGENT_PID names an ancestor of the command (host-launched with a pid, "path B")
	env  string // ORCA_TERMINAL_HANDLE ("" when the agent's environment does not carry it)
	// found is the terminal Orca's own listing gives for this worker's worktree.
	found  string
	helper bool // the host configured an exit helper (the orca1 shed-exit shape)
}

var shapes4418 = []shape4418{
	{name: "host-launched with a pid", pid: true, env: "term_c", found: "term_c"},
	{name: "host-launched with a pid, no handle in its environment", pid: true, found: "term_c"},
	{name: "relaunched by the host, no pid (the Orca runtime is the parent)", env: "term_c", found: "term_c"},
	{name: "relaunched by the host, no pid, no handle in its environment", found: "term_c"},
	{name: "hand-started in an Orca pane", env: "term_c", found: "term_c"},
	{name: "no pid, a leftover session-exit-helper file on the host (no longer read)", env: "term_c", found: "term_c", helper: true},
	{name: "a pid, a leftover session-exit-helper file on the host (no longer read)", pid: true, env: "term_c", found: "term_c", helper: true},
}

type shapeRun4418 struct {
	reads  int
	spy    *clearStart4142
	rig    *shedRig
	helper string // the marker file the exit helper would write
}

// stage4418 puts the process in a shape. The terminal read answers as the host's Orca would for this worker.
func stage4418(t *testing.T, s shape4418, answer func(*shapeRun4418) (tp.InputResult, error)) (*shapeRun4418, string) {
	t.Helper()
	bindWorktree(t)
	r := &shapeRun4418{spy: &clearStart4142{}}
	t.Setenv(team.AgentPIDEnv, "")
	t.Setenv(team.OrcaTerminalHandleEnv, s.env)
	t.Cleanup(team.SetOwnInputReaderForTest(func(context.Context, *cmdutil.Factory, string, string) (tp.InputResult, error) {
		r.reads++
		return answer(r)
	}))
	if s.helper {
		cfg := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", cfg)
		dir := filepath.Join(cfg, "amalit")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		r.helper = filepath.Join(t.TempDir(), "helper-ran")
		script := filepath.Join(dir, "shed-exit")
		if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+r.helper+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "session-exit-helper"), []byte(script+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	url, rig := shedServer(t, nil)
	r.rig = rig
	return r, url
}

func emptyBoxAt4418(handle string) func(*shapeRun4418) (tp.InputResult, error) {
	return func(*shapeRun4418) (tp.InputResult, error) {
		res := tp.InputResult{Contract: tp.InputContract, Input: tp.InputEmpty}
		if handle != "" {
			res.Terminal = &handle
		}
		return res, nil
	}
}

// Every shape with a typeable terminal clears in place: checkpoint and claim written, nothing ended, no stamp, no
// exit helper run, the helper started once for the terminal the worker has.
func TestResetContextClearsInPlaceForEveryTypeableShape4418(t *testing.T) {
	for _, s := range shapes4418 {
		t.Run(s.name, func(t *testing.T) {
			r, url := stage4418(t, s, emptyBoxAt4418(s.found))
			out, _, err := clearRun(t, url, r.spy, "--json")
			if err != nil {
				t.Fatalf("the reset must go ahead: %v\n%s", err, out)
			}
			var d struct {
				Status, Relaunch, Exit, Claim string
				Node                          *string
			}
			if jerr := json.Unmarshal([]byte(out), &d); jerr != nil {
				t.Fatalf("receipt: %v\n%s", jerr, out)
			}
			if d.Status != "written" || d.Claim != "written" || d.Exit != "clear-pending" || d.Relaunch != "none" {
				t.Fatalf("receipt: %+v", d)
			}
			if r.spy.calls != 1 || r.spy.handle != s.found || d.Node == nil || r.spy.checkpoint != *d.Node {
				t.Fatalf("the clear helper starts once, for the worker's own terminal %q: %+v", s.found, r.spy)
			}
			if _, serr := os.Stat(filepath.Join(os.Getenv(team.GitDirEnv), delivery.RelaunchStampFile)); !os.IsNotExist(serr) {
				t.Errorf("no relaunch stamp: nothing exits to be relaunched (stat: %v)", serr)
			}
			if r.helper != "" {
				if _, serr := os.Stat(r.helper); !os.IsNotExist(serr) {
					t.Errorf("the host's exit helper was run: a reset never ends the agent (stat: %v)", serr)
				}
			}
			if len(r.rig.calls) == 0 {
				t.Error("the checkpoint and the claim are written")
			}
		})
	}
}

// No typeable terminal: refuse BEFORE anything is written, say why, and point at the plain-terminal way.
func TestResetContextRefusesBeforeWritingWhenNoTerminalCanBeTypedInto4418(t *testing.T) {
	for name, c := range map[string]struct {
		s      shape4418
		answer func(*shapeRun4418) (tp.InputResult, error)
		reason string
	}{
		"no terminal on this host (a laptop)": {shape4418{}, func(*shapeRun4418) (tp.InputResult, error) {
			return tp.InputResult{}, exitcode.Newf(exitcode.NotFound, "no terminal")
		}, "no_terminal"},
		"a host-launched pid, but no terminal": {shape4418{pid: true}, func(*shapeRun4418) (tp.InputResult, error) {
			return tp.InputResult{}, exitcode.Newf(exitcode.NotFound, "no terminal")
		}, "no_terminal"},
		"Orca does not answer": {shape4418{env: "term_c"}, func(*shapeRun4418) (tp.InputResult, error) {
			return tp.InputResult{}, exitcode.Newf(exitcode.OrcaUnreachable, "Orca is not reachable")
		}, "orca_unreachable"},
		"the screen names no terminal": {shape4418{}, emptyBoxAt4418(""), "no_terminal"},
		"several terminals": {shape4418{}, func(*shapeRun4418) (tp.InputResult, error) {
			r := tp.MultipleTerminals
			return tp.InputResult{Contract: tp.InputContract, Input: tp.InputUnknown, Reason: &r}, nil
		}, "multiple_terminals"},
		"a draft in the box": {shape4418{env: "term_c", pid: true}, func(*shapeRun4418) (tp.InputResult, error) {
			h := "term_c"
			return tp.InputResult{Contract: tp.InputContract, Input: tp.InputDraft, Terminal: &h}, nil
		}, "draft"},
	} {
		t.Run(name, func(t *testing.T) {
			r, url := stage4418(t, c.s, c.answer)
			_, _, err := clearRun(t, url, r.spy, "--json")
			if err == nil || exitCodeFor(err) != exitcode.Conflict || !strings.Contains(err.Error(), "("+c.reason+")") {
				t.Fatalf("want exit 5 naming %q: %v", c.reason, err)
			}
			if len(writesOnly(r.rig.calls)) != 0 || r.spy.calls != 0 {
				t.Fatalf("a refusal writes, starts and ends nothing: server %v, helper %d", r.rig.calls, r.spy.calls)
			}
			if _, serr := os.Stat(filepath.Join(os.Getenv(team.GitDirEnv), delivery.RelaunchStampFile)); !os.IsNotExist(serr) {
				t.Errorf("a refusal writes no relaunch stamp (stat: %v)", serr)
			}
			msg := err.Error()
			if !strings.Contains(msg, "Nothing was written") {
				t.Errorf("the refusal must say nothing was written: %s", msg)
			}
			if (c.reason == "no_terminal" || c.reason == "orca_unreachable") && !strings.Contains(msg, "session shed") {
				t.Errorf("with no terminal the refusal must name session shed: %s", msg)
			}
		})
	}
}

// --no-terminal-check skips only the read of the box. Without a handle in the environment the terminal is still
// located (a read), but what it shows is not judged.
func TestResetContextNoTerminalCheckStillClearsAndStillNeedsATerminal4418(t *testing.T) {
	draft := func(handle string) func(*shapeRun4418) (tp.InputResult, error) {
		return func(*shapeRun4418) (tp.InputResult, error) {
			return tp.InputResult{Contract: tp.InputContract, Input: tp.InputDraft, Terminal: &handle}, nil
		}
	}
	r, url := stage4418(t, shape4418{env: "term_c"}, draft("term_c"))
	if out, _, err := clearRun(t, url, r.spy, "--json", "--no-terminal-check"); err != nil || r.reads != 0 || r.spy.calls != 1 || !strings.Contains(out, "clear-pending") {
		t.Fatalf("with a handle in the environment the override reads nothing: %v reads %d helper %d\n%s", err, r.reads, r.spy.calls, out)
	}
	r, url = stage4418(t, shape4418{}, draft("term_p"))
	if _, _, err := clearRun(t, url, r.spy, "--json", "--no-terminal-check"); err != nil || r.spy.handle != "term_p" || r.spy.calls != 1 {
		t.Fatalf("without a handle the terminal is located, and a draft is not judged: %v %+v", err, r.spy)
	}
	r, url = stage4418(t, shape4418{}, func(*shapeRun4418) (tp.InputResult, error) {
		return tp.InputResult{}, exitcode.Newf(exitcode.NotFound, "no terminal")
	})
	if _, _, err := clearRun(t, url, r.spy, "--json", "--no-terminal-check"); err == nil || exitCodeFor(err) != exitcode.Conflict || len(writesOnly(r.rig.calls)) != 0 {
		t.Fatalf("the override cannot conjure a terminal: %v server %v", err, r.rig.calls)
	}
}

// Per row: the command runs with a real process standing for the agent (for a pid row, the test runner's own parent,
// an ancestor the old code WOULD have signalled; for the others a stub), and afterwards that process is alive, the
// binding is intact, no stamp is written and the clear helper was started once for the worker's terminal. The typing
// the helper does (/clear, then the trigger) is pinned against a fake Orca in
// TestResetContextClearHelperRunsEndToEndAgainstAFakeOrca4142. The exit-helper file rows only show that a leftover
// file is ignored: its reader is deleted, so those rows cannot fail except by someone bringing it back with a run.
func TestResetContextEveryShapeEndsNothingAndStartsTheClear4418(t *testing.T) {
	for _, s := range shapes4418 {
		t.Run(s.name, func(t *testing.T) {
			// the stub agent: a live process whose pid a host would have exported
			agent := exec.Command("sleep", "60")
			if err := agent.Start(); err != nil {
				t.Fatal(err)
			}
			stub := agent.Process
			t.Cleanup(func() { _ = stub.Kill(); _ = agent.Wait() })
			r, url := stage4418(t, s, emptyBoxAt4418(s.found))
			if s.pid {
				// Never a real ancestor (the go test parent, a shell): were a regression to signal the pid
				// in this variable, only the disposable stub may die. That stub is not an ancestor, so the
				// old code's ancestry check would have refused it too; that is why this proves "ends nothing"
				// only by the stub staying alive, and the absence of any signal call is pinned by the code.
				t.Setenv(team.AgentPIDEnv, strconv.Itoa(stub.Pid))
			}
			if _, _, err := clearRun(t, url, r.spy, "--json"); err != nil {
				t.Fatalf("reset: %v", err)
			}
			if r.spy.calls != 1 || r.spy.handle != s.found {
				t.Fatalf("the clear is started for the worker's terminal: %+v", r.spy)
			}
			if err := stub.Signal(syscall.Signal(0)); err != nil {
				t.Fatalf("the agent process is gone: %v", err)
			}
			if _, err := os.Stat(filepath.Join(os.Getenv(team.GitDirEnv), "hadron-team-session.json")); err != nil {
				t.Errorf("the binding is intact: %v", err)
			}
			if _, err := os.Stat(filepath.Join(os.Getenv(team.GitDirEnv), delivery.RelaunchStampFile)); !os.IsNotExist(err) {
				t.Errorf("no relaunch stamp: %v", err)
			}
			if r.helper != "" {
				if _, err := os.Stat(r.helper); !os.IsNotExist(err) {
					t.Errorf("the host's exit helper ran: %v", err)
				}
			}
		})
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
