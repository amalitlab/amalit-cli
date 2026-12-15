package team

import (
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3845 item 1: a joined source whose assignment an earlier run removed is
// refused with a way on, not a dead end: check the source agent, then clear the
// mark. The --config source's advice is not changed.
func TestHostMoveJoinedSourceWithNoAssignmentSaysHowToGoOn3845(t *testing.T) {
	w := newBackWorld(t)
	delete(w.platform.assigned, "orca1")
	_, err := w.run("--yes")
	if exitcode.FromError(err) != exitcode.NotFound {
		t.Fatalf("err %v", err)
	}
	msg := err.Error()
	for _, want := range []string{"the worker has no assignment on the source host", "confirm the source agent is stopped", "only then clear the leave-alone mark", "leave the mark in place", "`hadron team worker leave-alone wkr1 --off --app app1"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in: %s", want, msg)
		}
	}
}

func TestHostMoveConfigSourceWithNoAssignmentKeepsItsAdvice3845(t *testing.T) {
	p := &movePlatform{source: "SERVER", assigned: map[string]bool{"m1": true}, live: true, trees: []string{"repo/iris"}}
	m := newMoveMachine(t)
	m.bind(t)
	seamMove(t, m.tree, stepIdle)
	_, err := runMove(t, p.serve(t).URL, "--config", m.config, "--yes")
	if exitcode.FromError(err) != exitcode.NotFound || strings.Contains(err.Error(), "--off") {
		t.Fatalf("err %v", err)
	}
	// An unquoted <...> pasted into a shell is a redirection.
	for _, want := range []string{"the worker has no assignment on the source host", "leave the leave-alone mark in place", "`hadron team host assign wkr1 --host orca1 --workdir '<its-worktree-there>' --family '<the-family-it-had-there>' --app app1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in: %v", want, err)
		}
	}
}

// cli#3845 item 2: the target's assignment is gone and the source's cannot be
// read, so whether an agent still runs there is unknown: nothing is stopped, the
// mark stays and the restore command is printed.
func TestHostMoveKeepsTheMarkWhenTheSourceReadFailsAfterTheTargetWasRemoved3845(t *testing.T) {
	p := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true},
		rows: map[string]map[string]any{"m1": ownSettings()}, live: true, trees: []string{"repo/iris"}}
	armed := false
	p.onHold = func() { p.assigned["m1"], armed = false, true }
	p.failRead = func(op, host string) bool { return armed && op == "TeamHostSetupWithProfile" && host == "orca1" }
	m := newMoveMachine(t)
	m.bind(t)
	procs := seamMove(t, m.tree, stepIdle)
	_, err := runMove(t, p.serve(t).URL, "--config", m.config, "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || len(procs.stoppedDirs()) != 0 || !p.held {
		t.Fatalf("err %v stopped %v held %t (%s)", err, procs.stoppedDirs(), p.held, p.log())
	}
	if w := strings.Join(p.writes(), " "); strings.Contains(w, "TeamHostUnassign") || strings.Contains(w, "SetWorkerLeaveAlone(false)") {
		t.Errorf("wrote %s", w)
	}
	for _, want := range []string{"stays marked leave-alone", "`hadron team host assign wkr1 --host m1 --workdir repo/iris --family codex --app app1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in: %s", want, err)
		}
	}
}

// cli#3845 item 3: the second read of a target that already had the worker
// fails: nothing is stopped or removed and the mark stays.
func TestHostMoveKeepsTheMarkWhenTheSecondTargetReadFails3845(t *testing.T) {
	p := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true},
		rows: map[string]map[string]any{"m1": ownSettings()}, live: true, trees: []string{"repo/iris"}}
	armed, served, readsBefore := false, 0, 0
	p.onHold = func() { armed = true }
	p.failRead = func(op, host string) bool {
		if op != "TeamHostSetupWithProfile" || host != "m1" {
			return false
		}
		if !armed {
			readsBefore++
			return false
		}
		served++
		return true
	}
	m := newMoveMachine(t)
	m.bind(t)
	procs := seamMove(t, m.tree, stepIdle)
	_, err := runMove(t, p.serve(t).URL, "--config", m.config, "--yes")
	// The target was read successfully (the preflight), then the injected
	// failure was served on the re-read, and that error is what the run says.
	if served != 1 || readsBefore == 0 {
		t.Fatalf("served %d injected target-read errors after %d good reads (%s)", served, readsBefore, p.log())
	}
	if err == nil || !strings.Contains(err.Error(), "the read failed") || !strings.Contains(err.Error(), "its assignment and the hold were left") {
		t.Fatalf("err %v", err)
	}
	if len(procs.stoppedDirs()) != 0 || !p.held || !p.assigned["orca1"] || !p.assigned["m1"] {
		t.Fatalf("stopped %v held %t assigned %v (%s)", procs.stoppedDirs(), p.held, p.assigned, p.log())
	}
	if w := strings.Join(p.writes(), " "); strings.Contains(w, "TeamHostUnassign") || strings.Contains(w, "SetWorkerLeaveAlone(false)") {
		t.Errorf("wrote %s", w)
	}
}
