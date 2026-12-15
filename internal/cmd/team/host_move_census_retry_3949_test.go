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
	"time"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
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
			after, unbind, refused, atRefusal := 0, 0, 0, 0
			failCensus3949(censusRefusals3949[0], 0, func(int) bool {
				if len(w.procs.stoppedDirs()) == 0 {
					return false
				}
				after++
				w.platform.mu.Lock()
				taken, ops := !w.platform.assigned["orca1"], len(w.platform.ops)
				w.platform.mu.Unlock()
				// Another report would first read the assignments again.
				if refused == 1 && atRefusal >= 0 {
					if ops != atRefusal {
						t.Errorf("the census was not taken again in the same attempt: %d requests, then %d", atRefusal, ops)
					}
					atRefusal = -1
				}
				if taken {
					unbind++
				}
				if refuse := step == "unbind" && unbind == 1 && taken || step == "report" && after == 2; refuse {
					refused, atRefusal = refused+1, ops
					return true
				}
				return false
			})
			streams, out, errOut := output.Test()
			if _, err := w.runWith(streams, out, "--report-for", "5s", "--yes"); err != nil {
				t.Fatal(err)
			}
			// The stop's, the report's and the unbind's, and the one taken again.
			wantUnbind := map[string]int{"report": 1, "unbind": 2}[step]
			if refused != 1 || after != 4 || unbind != wantUnbind {
				t.Errorf("refused %d, taken %d after the stop, %d of them to unbind; want 1, 4, %d", refused, after, unbind, wantUnbind)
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
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
				t.Error("the signal did not cancel the run")
			}
		}
		return 0, errors.New(censusRefusals3949[0])
	}
	_, err = w.run(w.sourceArgs("--repo", "owner/repo", "--yes")...)
	if exitcode.FromError(err) != exitcode.Cancelled || n != 1 || len(w.procs.stoppedDirs()) != 0 {
		t.Fatalf("err %v after %d, stopped %v", err, n, w.procs.stoppedDirs())
	}
}

func TestCensusAgain3949(t *testing.T) {
	refused := errors.New(censusRefusals3949[0])
	for name, c := range map[string]struct {
		cancelAt int // the take that cancels the run, 0 before the first
		okAt     int // the take that succeeds
		calls    int
		got      int
		err      error
	}{
		"the third one counts":        {cancelAt: -1, okAt: 3, calls: 3, got: 30},
		"three refused":               {cancelAt: -1, okAt: 4, calls: 3, err: refused},
		"cancelled before the first":  {cancelAt: 0, okAt: 1, calls: 0, err: context.Canceled},
		"cancelled during the first":  {cancelAt: 1, okAt: 2, calls: 1, err: context.Canceled},
		"cancelled during the second": {cancelAt: 2, okAt: 3, calls: 2, err: context.Canceled},
		"complete although cancelled": {cancelAt: 1, okAt: 1, calls: 1, got: 10},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if c.cancelAt == 0 {
				cancel()
			}
			calls := 0
			got, err := censusAgain(ctx, "", func(context.Context, string) (int, error) {
				calls++
				if calls == c.cancelAt {
					cancel()
				}
				if calls == c.okAt {
					return calls * 10, nil
				}
				return calls, refused
			})
			if calls != c.calls || got != c.got || !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
				t.Fatalf("got %d, %v after %d; want %d, %v after %d", got, err, calls, c.got, c.err, c.calls)
			}
		})
	}
}

// The idle timeout ending while a census is refused says the agent was not
// proven idle, not that a deadline passed. Also on the second of the two looks
// that prove it: the refused one is not a look that found the agent idle.
func TestHostMoveIdleTimeoutDuringARefusedCensus3949(t *testing.T) {
	for _, last := range []int{1, 2} {
		t.Run(fmt.Sprintf("look %d", last), func(t *testing.T) {
			w := newToPlatformWorld(t, false)
			owners, n := hostMoveOwners, 0
			hostMoveOwners = func(ctx context.Context, dir string) ([]hostpoller.AgentTerminal, error) {
				if n++; n != last {
					return owners(ctx, dir)
				}
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
					t.Error("the idle timeout did not end")
				}
				return nil, errors.New(censusRefusals3949[0])
			}
			_, err := w.run(w.sourceArgs("--repo", "owner/repo", "--yes", "--idle-timeout", "300ms")...)
			if exitcode.FromError(err) != exitcode.Conflict || !strings.Contains(err.Error(), "not proven idle within 300ms") || n != last || len(w.procs.stoppedDirs()) != 0 {
				t.Fatalf("err %v after %d, stopped %v", err, n, w.procs.stoppedDirs())
			}
		})
	}
}
