package resete2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// SwitchesEnv and RealOrcaEnv, with PlanEnv, are what a driver and the shim read.
const (
	SwitchesEnv = "RESET_E2E_SWITCHES"  // the case's helper test switches, comma separated
	RealOrcaEnv = "RESET_E2E_REAL_ORCA" // the real orca binary the shim passes calls to
	CallLogEnv  = "RESET_E2E_CALL_LOG"  // a file the shim appends one verb and fault to for each call
	CaseEnv     = "RESET_E2E_CASE"
	ShapeEnv    = "RESET_E2E_SHAPE"
	ToolEnv     = "RESET_E2E_TOOL"
)

// ExecEnv is an Env that delegates what touches a live host to a driver the operator supplies: `<driver> start`, `<driver>
// reset` (prints the Evidence as JSON) and `<driver> cleanup`. Bringing up a disposable worker needs a test App and a worker
// of its own, which is the host's business and carries no production grant; judging is this package's.
type ExecEnv struct {
	Driver  string
	Tgt     Target
	Timeout time.Duration
	Stderr  io.Writer

	cur  execRun     // the run in progress, for Reset and Cleanup
	home *ConfigHome // the run's throwaway config home
}

// Target is the one the driver was given.
func (e *ExecEnv) Target() Target { return e.Tgt }

func (e *ExecEnv) run(ctx context.Context, c Case, s Shape, tool Tool, verb string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, e.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.Driver, verb)
	plan, err := c.Plan.Encode()
	if err != nil {
		return nil, err
	}
	extra := []string{}
	if e.home != nil {
		extra = e.home.Env()
	}
	cmd.Env = append(append(os.Environ(), extra...),
		PlanEnv+"="+plan, SwitchesEnv+"="+strings.Join(c.Switches, ","),
		CaseEnv+"="+c.ID, ShapeEnv+"="+string(s), ToolEnv+"="+string(tool),
		"RESET_E2E_WORKER="+e.Tgt.Worker, "RESET_E2E_APP="+e.Tgt.App, "RESET_E2E_WORKTREE="+e.Tgt.Worktree,
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = e.Stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("driver %s: %w", verb, err)
	}
	return out.Bytes(), nil
}

var _ Env = (*ExecEnv)(nil)

type execRun struct {
	c    Case
	s    Shape
	tool Tool
}

// SupportedExit is the driver's exit code for "this case, shape or tool is not one I can run" (EX_USAGE-like, not a failure).
const SupportedExit = 64

// Supports asks the driver (`<driver> supports`): exit 0 yes, SupportedExit no. Any other failure counts as supported, so the
// run itself reports it.
func (e *ExecEnv) Supports(c Case, s Shape, tool Tool) bool {
	_, err := e.run(context.Background(), c, s, tool, "supports")
	var x *exec.ExitError
	return !errors.As(err, &x) || x.ExitCode() != SupportedExit
}

// Start runs `<driver> start`.
func (e *ExecEnv) Start(c Case, s Shape, tool Tool) error {
	e.cur = execRun{c, s, tool}
	h, err := NewConfigHome(e.Tgt.ScratchRoot)
	if err != nil {
		return err
	}
	e.home = h
	_, err = e.run(context.Background(), c, s, tool, "start")
	return err
}

// Reset runs `<driver> reset` and reads the Evidence it prints. An unknown field is refused: a driver that reports something
// the judge does not read is out of step with it.
func (e *ExecEnv) Reset(c Case) (Evidence, error) {
	r := e.cur
	b, err := e.run(context.Background(), c, r.s, r.tool, "reset")
	if err != nil {
		return Evidence{}, err
	}
	var ev Evidence
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ev); err != nil {
		return Evidence{}, fmt.Errorf("driver evidence: %w", err)
	}
	return ev, nil
}

// Cleanup runs `<driver> cleanup`; an error is reported on Stderr, never hides the run's own result.
func (e *ExecEnv) Cleanup() {
	r := e.cur
	if _, err := e.run(context.Background(), r.c, r.s, r.tool, "cleanup"); err != nil && e.Stderr != nil {
		fmt.Fprintln(e.Stderr, "reset-e2e: cleanup:", err)
	}
	if e.home != nil {
		e.home.Cleanup()
		e.home = nil
	}
}

// RunShim is the `orca` the CLI under test calls: it applies the plan in PlanEnv and passes every other call to the real
// orca in RealOrcaEnv, logging each call's verb and fault, never its arguments, to CallLogEnv.
func RunShim(getenv func(string) string, argv []string, stdout, stderr io.Writer) int {
	plan, err := DecodePlan(getenv(PlanEnv))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	real := getenv(RealOrcaEnv)
	if real == "" {
		fmt.Fprintln(stderr, RealOrcaEnv+" is not set")
		return 2
	}
	s := &Shim{Plan: plan, Sleep: time.Sleep, Real: func(a []string) (int, string, string) {
		var o, e bytes.Buffer
		cmd := exec.Command(real, a...)
		cmd.Stdout, cmd.Stderr, cmd.Stdin = &o, &e, os.Stdin
		err := cmd.Run()
		if err != nil {
			if x, ok := err.(*exec.ExitError); ok {
				return x.ExitCode(), o.String(), e.String()
			}
			return 1, "", err.Error()
		}
		return 0, o.String(), e.String()
	}}
	if path := getenv(CallLogEnv); path != "" {
		s.Count = fileCounter(path + ".count")
	}
	code, out, errOut := s.Handle(argv)
	if path := getenv(CallLogEnv); path != "" {
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			for _, l := range s.Log {
				fmt.Fprintln(f, l.String())
			}
			_ = f.Close()
		}
	}
	_, _ = io.WriteString(stdout, out)
	_, _ = io.WriteString(stderr, errOut)
	return code
}

// fileCounter counts matches per rule in a file, under a lock file, so the Nth call of a rule is counted across the `orca`
// processes one run starts. A count that cannot be kept faults nothing: it returns a number no Nth equals.
func fileCounter(path string) func(int) int {
	return func(i int) int {
		lock := path + ".lock"
		for try := 0; ; try++ {
			f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err == nil {
				_ = f.Close()
				break
			}
			if try >= 500 {
				return -1
			}
			time.Sleep(10 * time.Millisecond)
		}
		defer func() { _ = os.Remove(lock) }()
		counts := map[int]int{}
		if b, err := os.ReadFile(path); err == nil { // #nosec G304 -- beside the run's own call log
			_ = json.Unmarshal(b, &counts)
		}
		counts[i]++
		if b, err := json.Marshal(counts); err == nil {
			_ = os.WriteFile(path, b, 0o600)
		}
		return counts[i]
	}
}
