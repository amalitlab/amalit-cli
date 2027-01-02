// Command reset-e2e is the reset end-to-end harness (cli#4579): it runs the issue's cases on a disposable worker and judges the
// result from the agent's own transcript, the recover file, `--status`, the status record and the reset log, never the screen.
// It is a development and operations tool, not part of the released `amalit`.
//
//	reset-e2e run --driver <path> --worker e2e-disposable-… --test-app <app> --scratch-root <dir> --worktree <dir> [--shapes …] [--cases …]
//	reset-e2e orca-shim -- <orca arguments>      (the `orca` a run puts first in PATH to inject faults)
//	reset-e2e cases                              (the case table)
//	reset-e2e driver supports|start|reset|cleanup         (the host driver for a host with Orca and Claude Code; scripts/reset-e2e-driver calls it)
//
// Failure posts one line each (the case, the shape and a reason code) to team chat when --chat-app is given.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/resete2e"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: reset-e2e run|orca-shim|cases|driver")
		return 2
	}
	switch args[0] {
	case "orca-shim":
		rest := args[1:]
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		return resete2e.RunShim(os.Getenv, rest, stdout, stderr)
	case "cases":
		for _, c := range resete2e.Cases() {
			fmt.Fprintf(stdout, "%-32s %-13s %s\n", c.ID, c.Group, c.What)
		}
		return 0
	case "run":
		return runCmd(args[1:], stdout, stderr)
	case "driver":
		return driverCmd(args[1:], stdout, stderr)
	}
	fmt.Fprintln(stderr, "unknown command", args[0])
	return 2
}

func driverCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: reset-e2e driver supports|start|reset|cleanup")
		return 2
	}
	d := &resete2e.Driver{
		Getenv: os.Getenv, Sleep: time.Sleep, Now: time.Now, Poll: 2 * time.Second, Wait: 5 * time.Minute,
		Run: func(ctx context.Context, dir string, env []string, name string, a ...string) ([]byte, error) {
			c := exec.CommandContext(ctx, name, a...)
			c.Dir = dir
			c.Env = append(os.Environ(), env...)
			return c.Output()
		},
		PidIsAgent: func(pid int) bool {
			cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)) // #nosec G304 -- a pid this run recorded
			if err != nil {
				return false
			}
			environ, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid)) // #nosec G304 -- a pid this run recorded
			return err == nil && resete2e.IsAgentOfHome(cmdline, environ, os.Getenv("RESET_E2E_CONFIG_HOME"))
		},
		PidAlive: func(pid int) bool {
			p, err := os.FindProcess(pid)
			return err == nil && p.Signal(syscall.Signal(0)) == nil
		},
	}
	ctx := context.Background()
	switch args[0] {
	case "supports":
		if err := d.Supports(); err != nil {
			fmt.Fprintln(stderr, "reset-e2e driver:", err)
			return resete2e.SupportedExit
		}
	case "start":
		if err := d.Start(ctx); err != nil {
			fmt.Fprintln(stderr, "reset-e2e driver:", err)
			return 1
		}
	case "reset":
		ev, err := d.Reset(ctx)
		if err != nil {
			fmt.Fprintln(stderr, "reset-e2e driver:", err)
			return 1
		}
		if err := json.NewEncoder(stdout).Encode(ev); err != nil {
			return 1
		}
	case "cleanup":
		if err := d.Cleanup(ctx); err != nil {
			fmt.Fprintln(stderr, "reset-e2e driver:", err)
			return 1
		}
	default:
		fmt.Fprintln(stderr, "usage: reset-e2e driver supports|start|reset|cleanup")
		return 2
	}
	return 0
}

func runCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	driver := fs.String("driver", "", "the host driver (start, reset, cleanup) that brings up the disposable worker")
	worker := fs.String("worker", "", "the disposable worker's name; it must start with "+resete2e.DisposablePrefix)
	app := fs.String("app", "", "the App the worker is bound in (the test App)")
	testApp := fs.String("test-app", "", "the one test App a run may use")
	worktree := fs.String("worktree", "", "the scratch worktree, inside --scratch-root")
	scratch := fs.String("scratch-root", "", "the scratch directory every run's files live in")
	shapes := fs.String("shapes", "", "comma separated shapes (default: all)")
	cases := fs.String("cases", "", "comma separated case ids (default: all)")
	tool := fs.String("tool", "claude", "the agent: claude, codex, glm or kimi")
	chatApp := fs.String("chat-app", "", "post each failure to this App's team chat")
	stateFile := fs.String("state-file", "", "where the host keeps the tool versions last seen and the day's model-using runs")
	dailyCap := fs.Int("daily-cap", 60, "the most model-using runs in one UTC day (0 sets no cap); every started run counts one")
	realHome := fs.String("real-home", os.Getenv("HOME"), "the operator's home: its CLAUDE.md, AGENTS.md and settings must be byte-identical after a run")
	timeout := fs.Duration("driver-timeout", 10*time.Minute, "how long one driver call may take")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *app == "" {
		*app = *testApp
	}
	t := resete2e.Target{Worker: *worker, App: *app, TestApp: *testApp, Worktree: *worktree, ScratchRoot: *scratch}
	if err := t.Check(); err != nil {
		fmt.Fprintln(stderr, "reset-e2e:", err)
		return 2
	}
	if *driver == "" {
		fmt.Fprintln(stderr, "reset-e2e: --driver is required")
		return 2
	}
	sel, err := selectCases(*cases)
	if err != nil {
		fmt.Fprintln(stderr, "reset-e2e:", err)
		return 2
	}
	shs, err := selectShapes(*shapes)
	if err != nil {
		fmt.Fprintln(stderr, "reset-e2e:", err)
		return 2
	}
	post := func(line string) {
		fmt.Fprintln(stderr, line)
		if *chatApp != "" {
			if out, err := exec.Command("amalit", "team", "chat", "post", "--app", *chatApp, line).CombinedOutput(); err != nil {
				fmt.Fprintf(stderr, "reset-e2e: chat post failed: %v %s\n", err, strings.TrimSpace(string(out)))
			}
		}
	}
	var st resete2e.State
	if *stateFile != "" {
		if st, err = resete2e.LoadState(*stateFile); err != nil {
			fmt.Fprintln(stderr, "reset-e2e:", err)
			return 2
		}
	}
	prev := st.Versions
	st.Versions = resete2e.CollectVersions(func(name string, a ...string) (string, error) {
		out, err := exec.Command(name, a...).Output()
		return string(out), err
	})
	var real []string
	if *realHome != "" {
		real = resete2e.RealConfigPaths(*realHome)
	}
	res := resete2e.Run(resete2e.RunOptions{
		Env:   &resete2e.ExecEnv{Driver: *driver, Tgt: t, Timeout: *timeout, Stderr: stderr},
		Cases: sel, Shapes: shs, Tool: resete2e.Tool(*tool), Post: post,
		RealPaths: real, Versions: st.Versions, PrevVersions: prev,
		// Every started run launches the agent, whatever the case does after, so every run counts against the cap.
		Allow: func(resete2e.Case) bool { return st.Allow(time.Now(), *dailyCap) },
	})
	if *stateFile != "" {
		if err := resete2e.SaveState(*stateFile, st); err != nil {
			fmt.Fprintln(stderr, "reset-e2e: state file:", err)
		}
	}
	fmt.Fprintf(stdout, "reset-e2e: %d passed, %d failed\n", res.Passed, res.Failed)
	if res.Failed > 0 {
		return 1
	}
	return 0
}

func selectCases(list string) ([]resete2e.Case, error) {
	all := resete2e.Cases()
	if list == "" {
		return all, nil
	}
	var out []resete2e.Case
	for _, id := range strings.Split(list, ",") {
		i := slices.IndexFunc(all, func(c resete2e.Case) bool { return c.ID == id })
		if i < 0 {
			return nil, fmt.Errorf("no case %q (reset-e2e cases lists them)", id)
		}
		out = append(out, all[i])
	}
	return out, nil
}

func selectShapes(list string) ([]resete2e.Shape, error) {
	if list == "" {
		return resete2e.Shapes(), nil
	}
	var out []resete2e.Shape
	for _, s := range strings.Split(list, ",") {
		if !slices.Contains(resete2e.Shapes(), resete2e.Shape(s)) {
			return nil, fmt.Errorf("no shape %q", s)
		}
		out = append(out, resete2e.Shape(s))
	}
	return out, nil
}
