package team

import (
	"context"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// hadron-cli#3832: every clear of the mark `team host move` set names that
// mark (expectedLeaveAloneAt), so a newer mark an operator wrote in between
// survives, and a server that cannot honour it is never answered with a plain
// clear.

// clears are the inputs of the clears sent, in order.
func clears3832(p *movePlatform) []map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []map[string]any
	for _, in := range p.setInputs {
		if on, _ := in["leaveAlone"].(bool); !on {
			out = append(out, in)
		}
	}
	return out
}

// replaceMark is an operator marking the worker anew: another reason, another time.
func replaceMark3832(p *movePlatform, reason string) func() {
	return func() {
		p.heldReason, p.heldAt = reason, ""
		p.markedAt()
	}
}

// stopsAfterTheHold makes a source run fail after it held the worker and
// before it stopped anything, so it undoes its own hold (the 3790 case).
func stopsAfterTheHold3832(t *testing.T, w *backWorld) {
	t.Helper()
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
}

// The mark is written without an expectation, and the source run's own undo
// names the time the server answered its set with.
func TestSourceUndoNamesItsOwnMark3832(t *testing.T) {
	w := newBackWorld(t)
	stopsAfterTheHold3832(t, w)
	if _, err := w.run("--idle-timeout", "50ms", "--yes"); exitcode.FromError(err) != exitcode.Conflict {
		t.Fatalf("err %v", err)
	}
	if w.platform.held || len(w.platform.setAts) != 1 {
		t.Fatalf("held %t, marks %v (%s)", w.platform.held, w.platform.setAts, w.platform.log())
	}
	if _, has := w.platform.setInputs[0]["expectedLeaveAloneAt"]; has {
		t.Errorf("a mark names no expectation, and an omitted field is not null: %v", w.platform.setInputs[0])
	}
	cl := clears3832(w.platform)
	if len(cl) != 1 || cl[0]["expectedLeaveAloneAt"] != w.platform.setAts[0] {
		t.Fatalf("the clear must name the set answer's time %q: %v", w.platform.setAts[0], cl)
	}
}

// A mark written between the source run's read and its clear survives, and the
// run says so; its own failure is the one it ends with.
func TestSourceUndoLeavesANewerMark3832(t *testing.T) {
	w := newBackWorld(t)
	stopsAfterTheHold3832(t, w)
	w.platform.beforeClear = replaceMark3832(w.platform, "I am working on it")
	streams, out, errOut := output.Test()
	_, err := w.runWith(streams, out, "--idle-timeout", "50ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict {
		t.Fatalf("the run's own failure is unchanged: %v", err)
	}
	if !w.platform.held || w.platform.heldReason != "I am working on it" {
		t.Fatalf("the newer mark was cleared: held %t %q (%s)", w.platform.held, w.platform.heldReason, w.platform.log())
	}
	if note := errOut.String(); !strings.Contains(note, "newer") || !strings.Contains(note, "worker leave-alone wkr1 --off") {
		t.Errorf("the note must say a newer mark was left and how to remove it: %q", note)
	}
}

// The same mark text written again between the set and the release: the run
// names the time of ITS set, not the one it reads later.
func TestSourceUndoIgnoresAnEqualReasonWrittenLater3832(t *testing.T) {
	w := newBackWorld(t)
	stopsAfterTheHold3832(t, w)
	first := true
	w.platform.afterSet = func() {
		if first { // another writer copied the text and set a mark of its own
			first = false
			w.platform.heldAt = ""
			w.platform.markedAt()
		}
	}
	if _, err := w.run("--idle-timeout", "50ms", "--yes"); exitcode.FromError(err) != exitcode.Conflict {
		t.Fatalf("err %v", err)
	}
	if !w.platform.held {
		t.Fatalf("a mark another writer set was cleared: %s", w.platform.log())
	}
}

// A mark whose set reply was lost has no answer to take a time from: the clear
// names the time of the read that matched the reason.
func TestSourceUndoOfALostReplyNamesTheMarkItRead3832(t *testing.T) {
	w := newBackWorld(t)
	w.platform.lostMarkReply = true
	if _, err := w.run("--yes"); err == nil {
		t.Fatal("no error")
	}
	cl := clears3832(w.platform)
	if w.platform.held || len(cl) != 1 || cl[0]["expectedLeaveAloneAt"] != w.platform.setAts[0] {
		t.Fatalf("held %t, clears %v, marks %v", w.platform.held, cl, w.platform.setAts)
	}
}

// The target run's clear, the normal end of a move, names the mark it read, and
// a newer mark survives it: the move carries on and says so.
func TestTargetClearNamesTheMarkAndLeavesANewerOne3832(t *testing.T) {
	for name, race := range map[string]bool{"unraced": false, "a newer mark between read and clear": true} {
		t.Run(name, func(t *testing.T) {
			w := newBackWorld(t)
			w.platform.assigned["m1"] = true
			w.platform.held, w.platform.heldReason = true, backHoldReason("orca1", "s1")
			if race {
				w.platform.beforeClear = replaceMark3832(w.platform, "I am working on it")
			}
			reportAsSource(t, w)
			w.procs.setAgents(0)
			w.procs.bindAs = func() { w.target.bind(t) }
			streams, out, errOut := output.Test()
			if _, err := w.runWith(streams, out, "--config", w.target.config, "--receipt", backReceipt(), "--yes"); err != nil {
				t.Fatalf("%v (%s)", err, w.platform.log())
			}
			cl := clears3832(w.platform)
			if len(cl) != 1 || cl[0]["expectedLeaveAloneAt"] == nil || cl[0]["expectedLeaveAloneAt"] == "" {
				t.Fatalf("the clear names no mark: %v", cl)
			}
			if race {
				if !w.platform.held || w.platform.heldReason != "I am working on it" || !strings.Contains(errOut.String(), "newer") {
					t.Fatalf("held %t %q, note %q", w.platform.held, w.platform.heldReason, errOut.String())
				}
			} else if w.platform.held {
				t.Fatalf("the mark outlived the move")
			}
			if len(w.procs.launched) != 1 {
				t.Fatalf("the move must go on to launch: %v", w.procs.launched)
			}
		})
	}
}

// The target run of a move to a host the platform runs clears through the same
// release (#3903).
func TestPlatformRunTargetClearNamesTheMark3832(t *testing.T) {
	w := newToPlatformWorld(t, false)
	w.platform.checkIns = 2
	w.sourceThenTarget(t)
	cl := clears3832(w.platform)
	if len(cl) != 1 || cl[0]["expectedLeaveAloneAt"] != w.platform.setAts[0] || w.platform.held {
		t.Fatalf("clears %v, marks %v, held %t", cl, w.platform.setAts, w.platform.held)
	}
}

// A server without the field is not answered with a plain clear: the mark
// stays and the error says what to run.
func TestAServerWithoutTheFieldGetsNoPlainClear3832(t *testing.T) {
	w := newBackWorld(t)
	stopsAfterTheHold3832(t, w)
	w.platform.oldServer = true
	_, err := w.run("--idle-timeout", "50ms", "--yes")
	if err == nil {
		t.Fatal("no error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "too old") || !strings.Contains(msg, "hadron team worker leave-alone wkr1 --off") {
		t.Errorf("the error must say the server is too old and name the manual command: %q", msg)
	}
	if !w.platform.held || strings.Contains(w.platform.log(), "SetWorkerLeaveAlone(false)") {
		t.Fatalf("a plain clear was sent: held %t (%s)", w.platform.held, w.platform.log())
	}
	if exitcode.FromError(err) != exitcode.Conflict {
		t.Errorf("exit code %d, want the run's own %d", exitcode.FromError(err), exitcode.Conflict)
	}
}

// A mark the server gives no time for cannot be named, so it is not cleared.
func TestAMarkWithNoTimeIsNotCleared3832(t *testing.T) {
	w := newBackWorld(t)
	w.platform.assigned["m1"] = true
	w.platform.held, w.platform.heldReason, w.platform.hideAt = true, backHoldReason("orca1", "s1"), true
	reportAsSource(t, w)
	w.procs.setAgents(0)
	w.procs.bindAs = func() { w.target.bind(t) }
	_, err := w.run("--config", w.target.config, "--receipt", backReceipt(), "--yes")
	if err == nil || !strings.Contains(err.Error(), "hadron team worker leave-alone wkr1 --off") {
		t.Fatalf("want a refusal naming the manual command, got %v", err)
	}
	if !w.platform.held || len(clears3832(w.platform)) != 0 {
		t.Fatalf("a clear naming no mark was sent: %v", clears3832(w.platform))
	}
}
