package team

// hadron-cli#3835: a failed move leaves its target assigned and held. A second
// move to another host released, or could outlive, that hold, so two hosts
// could start the worker.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

func TestHostMoveRefusesWhileAnotherHostHoldsTheWorker3835(t *testing.T) {
	for name, c := range map[string]struct {
		joined, binding, failsBeforeStop bool
	}{
		"config source":                          {binding: true},
		"config source, fails before the stop":   {binding: true, failsBeforeStop: true},
		"config source, no binding":              {},
		"joined source":                          {joined: true, binding: true},
		"joined source, fails before the stop":   {joined: true, binding: true, failsBeforeStop: true},
		"joined source, no binding on host kept": {joined: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBackWorld(t)
			w.platform.joined, w.platform.others = c.joined, []string{"m2"}
			if c.binding {
				leftBinding(t, w.target.tree, w.url)
			}
			// The second run is told --to m2: cobra takes the last value.
			move := func(args ...string) (string, error) {
				if !c.joined {
					args = append([]string{"--config", w.source.config}, args...)
				}
				return w.run(append(args, "--yes")...)
			}
			// The first run, to m1, ends with m1 assigned and held: the source's
			// unassign is refused (config), or the hold did not stop the source
			// and the undo was refused (joined).
			w.platform.refuseUnassign, w.platform.ignoresHold = true, c.joined
			if _, err := move(); err == nil || !w.platform.held || !w.platform.assigned["m1"] {
				t.Fatalf("the first run was to fail with m1 assigned and held: %v (%s)", err, w.platform.log())
			}
			w.platform.refuseUnassign, w.platform.ignoresHold = false, c.failsBeforeStop
			if c.failsBeforeStop && !c.joined {
				w.platform.failAssigns = 1
			}
			hold, before := w.platform.heldReason, len(w.platform.writes())
			receiptPath := filepath.Join(t.TempDir(), "r.json")
			args := []string{"--to", "m2", "--receipt-out", receiptPath}
			if c.joined {
				args = append(args, "--report-for", "50ms")
			}
			_, err := move(args...)
			if exitcode.FromError(err) != exitcode.Conflict {
				t.Fatalf("the second move was not refused: %v (%s)", err, w.platform.log())
			}
			for _, say := range []string{"host m1", "`hadron team host unassign wkr1 --host m1 --app ", "`hadron team worker leave-alone wkr1 --off --app "} {
				if !strings.Contains(err.Error(), say) {
					t.Errorf("the refusal does not say %q: %v", say, err)
				}
			}
			if at := strings.Index(err.Error(), "leave-alone wkr1 --off"); at < strings.Index(err.Error(), "host unassign wkr1") {
				t.Errorf("the mark is not cleared last: %v", err)
			}
			if got := w.platform.writes()[before:]; len(got) != 0 || w.platform.assigned["m2"] || !w.platform.held || w.platform.heldReason != hold || len(w.procs.stoppedDirs()) != 0 {
				t.Errorf("writes %v, m2 %v, held %v, reason %q, stopped %v", got, w.platform.assigned["m2"], w.platform.held, w.platform.heldReason, w.procs.stoppedDirs())
			}
			if _, serr := os.Stat(receiptPath); !errors.Is(serr, os.ErrNotExist) {
				t.Errorf("a receipt was written: %v", serr)
			}
			repair := &targetRepair{t: t, url: w.url, tree: w.target.tree, journal: moveJournal{}}
			repair.run()
			if repair.launches != 0 {
				t.Errorf("m1 launched %d agent(s)", repair.launches)
			}

			// The same move again takes its hold up and gets its receipt.
			w.platform.ignoresHold, w.platform.failAssigns = false, 0
			again := []string{"--receipt-out", receiptPath}
			if c.joined {
				again = append(again, "--report-for", "50ms")
			}
			_, err = move(again...)
			if _, serr := os.Stat(receiptPath); serr != nil {
				t.Fatalf("the move to m1 again gave no receipt: %v (%s)", err, w.platform.log())
			}
		})
	}
}

// The source was already unassigned by the unfinished move, so giving it up
// takes the assignment back there before the mark comes off.
func TestHostMoveRefusalRestoresARemovedSource3835(t *testing.T) {
	w := newBackWorld(t)
	w.platform.joined, w.platform.others = false, []string{"m2"}
	w.platform.deafAfterUnassign = true
	if _, err := w.run("--config", w.source.config, "--yes", "--report-timeout", "50ms"); err == nil || w.platform.assigned["orca1"] || !w.platform.held {
		t.Fatalf("the first run was to fail after the unassign: %v (%s)", err, w.platform.log())
	}
	before := len(w.platform.writes())
	_, err := w.run("--config", w.source.config, "--to", "m2", "--from-workdir", "repo/iris", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict {
		t.Fatalf("not refused: %v (%s)", err, w.platform.log())
	}
	msg := err.Error()
	unassign, assign, off := strings.Index(msg, "host unassign wkr1 --host m1"), strings.Index(msg, "host assign wkr1 --host orca1"), strings.Index(msg, "leave-alone wkr1 --off")
	if unassign < 0 || assign < unassign || off < assign {
		t.Errorf("want unassign m1, assign orca1, then the mark: %v", err)
	}
	if got := w.platform.writes()[before:]; len(got) != 0 {
		t.Errorf("writes %v", got)
	}
}

// With --to assigned too, a move to the other host would be refused as well, so
// the way on is to take that host off and run this again, and giving up takes
// the worker off both before the mark.
func TestHostMoveRefusalWithTheTargetAssignedToo3835(t *testing.T) {
	w := newBackWorld(t)
	w.platform.joined, w.platform.others = false, []string{"m2"}
	w.platform.assigned["m1"], w.platform.assigned["m2"] = true, true
	w.platform.held, w.platform.heldReason = true, "held by `team host move` off host orca1 to host m1 for session s1 (hadron-cli#3826)"
	_, err := w.run("--config", w.source.config, "--yes")
	if exitcode.FromError(err) != exitcode.Conflict {
		t.Fatalf("not refused: %v (%s)", err, w.platform.log())
	}
	msg := err.Error()
	if strings.Contains(msg, "--to m2") {
		t.Errorf("it advises a move that would be refused: %v", err)
	}
	again, off := strings.Index(msg, "run this again"), strings.Index(msg, "leave-alone wkr1 --off")
	if again < strings.Index(msg, "host unassign wkr1 --host m2") || off < strings.Index(msg, "host unassign wkr1 --host m1") {
		t.Errorf("want m2 off then run again, and m1 off before the mark: %v", err)
	}
	// Following the first way out works.
	delete(w.platform.assigned, "m2")
	if _, err := w.run("--config", w.source.config, "--yes"); err != nil {
		t.Fatalf("after taking m2 off: %v (%s)", err, w.platform.log())
	}
}

// The preflight's read is minutes old at the hold, so it is read again there.
func TestHostMoveRefusesAMoveThatAppearedWhileWaiting3835(t *testing.T) {
	w := newBackWorld(t)
	w.platform.joined, w.platform.others = false, []string{"m2"}
	const other = "held by `team host move` off host orca1 to host m2 for session s1 (hadron-cli#3826)"
	run := orcaRunner
	orcaRunner = func(bin string) orcaterm.Runner {
		w.platform.mu.Lock()
		w.platform.held, w.platform.heldReason, w.platform.assigned["m2"] = true, other, true
		w.platform.mu.Unlock()
		return run(bin)
	}
	_, err := w.run("--config", w.source.config, "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || !strings.Contains(err.Error(), "host m2") {
		t.Fatalf("not refused: %v (%s)", err, w.platform.log())
	}
	if w.platform.assigned["m1"] || !w.platform.held || w.platform.heldReason != other {
		t.Errorf("m1 %v, held %v, reason %q", w.platform.assigned["m1"], w.platform.held, w.platform.heldReason)
	}
}

// A person's mark, or a further host without a move's mark, refuses nothing.
func TestHostMoveWithAThirdHostAndNoMoveHold3835(t *testing.T) {
	for name, mark := range map[string]string{"unmarked": "", "a person's mark": "on leave"} {
		t.Run(name, func(t *testing.T) {
			w := newBackWorld(t)
			w.platform.joined = false
			w.platform.assigned["m2"] = true
			w.platform.held, w.platform.heldReason = mark != "", mark
			if _, err := w.run("--config", w.source.config, "--yes"); err != nil {
				t.Fatalf("%v (%s)", err, w.platform.log())
			}
		})
	}
}
