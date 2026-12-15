package team

// hadron-cli#3949: a refused process census is taken again, 3 in all, before a
// move gives up. A refused one never counts as "no agent".

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// Refusals of the strict census; the second is a pid whose parent or start time
// changed between its two looks.
var censusRefusals3949 = []string{
	"relaunch census identity unavailable for pid 4242",
	"relaunch census pid 4242 changed during observation",
}

// failCensus3949 refuses the censuses that fail picks by number, from 1, each
// with what an agent count read before the refusal could be.
func failCensus3949(msg string, partial int, fail func(n int) bool) *int {
	census, n := hostMoveCensus, 0
	hostMoveCensus = func(ctx context.Context, dir string) (int, error) {
		if n++; fail(n) {
			return partial, errors.New(msg)
		}
		return census(ctx, dir)
	}
	return &n
}

func failOwners3949(msg string, fail func(n int) bool) *int {
	owners, n := hostMoveOwners, 0
	hostMoveOwners = func(ctx context.Context, dir string) ([]hostpoller.AgentTerminal, error) {
		if n++; fail(n) {
			return []hostpoller.AgentTerminal{{PID: 9, Handle: "term_other"}}, errors.New(msg)
		}
		return owners(ctx, dir)
	}
	return &n
}

func never3949(int) bool { return false }

// Whichever census of the whole move is refused once, the move completes.
func TestHostMoveTakesAnyRefusedCensusAgain3949(t *testing.T) {
	for seam, inject := range map[string]func(msg string, fail func(int) bool) *int{
		"census": func(msg string, fail func(int) bool) *int { return failCensus3949(msg, 5, fail) },
		"owners": failOwners3949,
	} {
		taken := inject3949(t, inject, never3949)
		if taken < 2 {
			t.Fatalf("%s: a plain move takes it %d time(s)", seam, taken)
		}
		for k := 1; k <= taken; k++ {
			t.Run(fmt.Sprintf("%s/%d of %d", seam, k, taken), func(t *testing.T) {
				if got := inject3949(t, inject, func(n int) bool { return n == k }); got != taken+1 {
					t.Fatalf("taken %d times, want one more than %d", got, taken)
				}
			})
		}
	}
}

func inject3949(t *testing.T, inject func(string, func(int) bool) *int, fail func(int) bool) int {
	t.Helper()
	w := newToPlatformWorld(t, false)
	n := inject(censusRefusals3949[0], fail)
	w.sourceThenTarget(t)
	return *n
}

// Refused every time before the stop: 3 censuses, and nothing is stopped.
func TestHostMoveStopsNothingOnACensusRefusedEveryTime3949(t *testing.T) {
	always := func(int) bool { return true }
	for _, msg := range censusRefusals3949 {
		for seam, inject := range map[string]func() *int{
			"census": func() *int { return failCensus3949(msg, 0, always) },
			"owners": func() *int { return failOwners3949(msg, always) },
		} {
			t.Run(seam+"/"+msg, func(t *testing.T) {
				w := newToPlatformWorld(t, false)
				n := inject()
				receipt := filepath.Join(t.TempDir(), "r.json")
				_, err := w.run(w.sourceArgs("--repo", "owner/repo", "--receipt-out", receipt, "--yes")...)
				if err == nil || !strings.Contains(err.Error(), msg) {
					t.Fatalf("err %v", err)
				}
				if *n != 3 {
					t.Errorf("taken %d times, want 3", *n)
				}
				if got := w.procs.stoppedDirs(); len(got) != 0 || receiptWritten(receipt) {
					t.Errorf("stopped %v, receipt %t", got, receiptWritten(receipt))
				}
			})
		}
	}
}

// Refused every time after the stop: 3 censuses and no receipt, and the worker
// stays held and assigned to the source. The refused reads say 0 agents.
func TestHostMoveWritesNoReceiptOnACensusRefusedAfterTheStop3949(t *testing.T) {
	for _, msg := range censusRefusals3949 {
		t.Run(msg, func(t *testing.T) {
			w := newToPlatformWorld(t, false)
			after := 0
			failCensus3949(msg, 0, func(int) bool {
				if len(w.procs.stoppedDirs()) == 0 {
					return false
				}
				after++
				return true
			})
			receipt := filepath.Join(t.TempDir(), "r.json")
			_, err := w.run(w.sourceArgs("--repo", "owner/repo", "--receipt-out", receipt, "--yes")...)
			if err == nil || !strings.Contains(err.Error(), msg) {
				t.Fatalf("err %v", err)
			}
			if after != 3 {
				t.Errorf("taken %d times after the stop, want 3", after)
			}
			if receiptWritten(receipt) || !w.platform.held || !w.platform.assigned["orca1"] {
				t.Errorf("receipt %t held %t assigned %v", receiptWritten(receipt), w.platform.held, w.platform.assigned)
			}
		})
	}
}

// The target half refuses the same way, and launches nothing.
func TestHostMoveTargetLaunchesNothingOnACensusRefusedEveryTime3949(t *testing.T) {
	w := newBackWorld(t)
	w.platform.assigned["m1"], w.platform.held, w.procs.agents = true, true, 0
	n := failCensus3949(censusRefusals3949[0], 0, func(int) bool { return true })
	_, err := w.run("--config", w.target.config, "--receipt", backReceipt(), "--yes")
	if err == nil || !strings.Contains(err.Error(), censusRefusals3949[0]) || *n != 3 {
		t.Fatalf("err %v after %d", err, *n)
	}
	if len(w.procs.launched) != 0 || len(w.platform.writes()) != 0 {
		t.Fatalf("launched %v writes %v", w.procs.launched, w.platform.writes())
	}
}

// Closing the stopped agent's tab looks again by itself, once per look, so the
// retry is not added to it: 8 looks may close, as before.
func TestHostMoveDoesNotMultiplyTheTabCloseCensus3949(t *testing.T) {
	w := newToPlatformWorld(t, false)
	w.leaveTab(stoppedScreen(t, "codex-killed"), true)
	after := 0
	failCensus3949(censusRefusals3949[0], 0, func(int) bool {
		if len(w.procs.stoppedDirs()) == 0 {
			return false
		}
		after++
		return after > 1 // the one that decides the stop succeeds
	})
	receipt := filepath.Join(t.TempDir(), "r.json")
	_, err := w.run(w.sourceArgs("--repo", "owner/repo", "--receipt-out", receipt, "--yes")...)
	if err == nil || !strings.Contains(err.Error(), censusRefusals3949[0]) || receiptWritten(receipt) || len(w.procs.closedTabs()) != 0 {
		t.Fatalf("err %v receipt %t closed %v", err, receiptWritten(receipt), w.procs.closedTabs())
	}
	if want := 1 + clearReads - clearSettled + 1; after != want {
		t.Fatalf("taken %d times after the stop, want %d", after, want)
	}
}

// A joined source reports, then removes its binding, each on a census of its
// own: one refused once costs neither a report nor the binding's removal.
func TestHostMoveReportingTakesARefusedCensusAgain3949(t *testing.T) {
	for _, step := range []string{"report", "unbind"} {
		t.Run(step, func(t *testing.T) {
			w := newBackWorld(t)
			w.platform.onReport = func() {
				w.platform.assigned["orca1"] = false // the target run takes over
			}
			after, unbind := 0, 0
			failCensus3949(censusRefusals3949[0], 0, func(int) bool {
				if len(w.procs.stoppedDirs()) == 0 {
					return false
				}
				after++
				w.platform.mu.Lock()
				taken := !w.platform.assigned["orca1"]
				w.platform.mu.Unlock()
				if taken {
					unbind++
					return step == "unbind" && unbind == 1
				}
				return step == "report" && after == 2
			})
			streams, out, errOut := output.Test()
			if _, err := w.runWith(streams, out, "--report-for", "5s", "--yes"); err != nil {
				t.Fatal(err)
			}
			if s := errOut.String(); strings.Contains(s, "did not go through") || strings.Contains(s, "was left") {
				t.Errorf("stderr: %s", s)
			}
			if _, err := os.Stat(w.source.binding()); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the source binding stayed: %v", err)
			}
		})
	}
}

// Ctrl-C while a census is refused ends the run without another one.
func TestHostMoveCancelledTakesNoOtherCensus3949(t *testing.T) {
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	w := newToPlatformWorld(t, false)
	n := 0
	hostMoveCensus = func(ctx context.Context, _ string) (int, error) {
		if n++; n == 1 {
			if err := self.Signal(os.Interrupt); err != nil {
				return 0, err
			}
			<-ctx.Done()
		}
		return 0, errors.New(censusRefusals3949[0])
	}
	_, err = w.run(w.sourceArgs("--repo", "owner/repo", "--yes")...)
	if err == nil || n != 1 || len(w.procs.stoppedDirs()) != 0 {
		t.Fatalf("err %v after %d, stopped %v", err, n, w.procs.stoppedDirs())
	}
}
