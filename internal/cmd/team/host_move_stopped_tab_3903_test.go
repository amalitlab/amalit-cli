package team

// hadron-cli#3903, QA at d866bd30: the tab a stopped agent leaves can read
// locked to the source's health sweep, and then the target run refuses it. The
// screens are real ones (internal/orcaterm/testdata/stopped-agent-3903).

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

const closedIris = "--terminal term_iris --json"

func stoppedScreen(t *testing.T, name string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "orcaterm", "testdata", "stopped-agent-3903", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Result struct {
			Terminal struct {
				Tail []string `json:"tail"`
			} `json:"terminal"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Result.Terminal.Tail) == 0 {
		t.Fatalf("%s: %v", name, err)
	}
	return doc.Result.Terminal.Tail
}

// leaveTab makes the stopped agent leave a tab with this screen, which the
// source's sweep reports as locked until it is closed.
func (w *toPlatformWorld) leaveTab(screen []string, readsLocked bool) {
	w.procs.left = screen
	w.platform.leftTab = func() bool {
		w.procs.mu.Lock()
		defer w.procs.mu.Unlock()
		return readsLocked && w.procs.agents == 0 && len(w.procs.closed) == 0
	}
}

// Both halves complete with nobody closing a tab by hand: the source run closes
// the one that reads locked, and leaves one that already reads as a shell.
func TestHostMoveClosesTheStoppedAgentsTab3903(t *testing.T) {
	for name, locked := range map[string]bool{
		"codex-killed": true, "claude-killed": true, "claude-inline-terminated": true,
		"codex-terminated": false, "claude-terminated": false,
	} {
		for source, joined := range map[string]bool{"--config source": false, "joined source": true} {
			t.Run(name+"/"+source, func(t *testing.T) {
				w := newToPlatformWorld(t, joined)
				w.leaveTab(stoppedScreen(t, name), locked)
				w.sourceThenTarget(t)
				want := []string{}
				if locked {
					want = append(want, closedIris)
				}
				if got := w.procs.closedTabs(); !slices.Equal(got, want) {
					t.Fatalf("closed %q, want %q", got, want)
				}
			})
		}
	}
}

// A source run interrupted between the stop and the close is simply repeated,
// and so is one whose agent was already gone.
func TestHostMoveRepeatClosesTheTabAnEarlierRunLeft3903(t *testing.T) {
	w := newToPlatformWorld(t, false)
	w.leaveTab(stoppedScreen(t, "codex-killed"), true)
	w.procs.agents = 0
	w.platform.terminal = ""
	w.sourceThenTarget(t)
	if got := w.procs.closedTabs(); !slices.Equal(got, []string{closedIris}) {
		t.Fatalf("closed %q", got)
	}
}

// A census refused because a process ended under it is taken again.
func TestHostMoveTakesARefusedCensusAgainBeforeClosing3903(t *testing.T) {
	w := newToPlatformWorld(t, false)
	w.leaveTab(stoppedScreen(t, "claude-killed"), true)
	census, after := hostMoveCensus, 0
	hostMoveCensus = func(ctx context.Context, dir string) (int, error) {
		if len(w.procs.stoppedDirs()) > 0 {
			if after++; after == 2 {
				return 0, errors.New("census identity unavailable")
			}
		}
		return census(ctx, dir)
	}
	w.sourceThenTarget(t)
	if got := w.procs.closedTabs(); !slices.Equal(got, []string{closedIris}) || after < 3 {
		t.Fatalf("closed %q after %d", got, after)
	}
}

// Nothing is closed, and no receipt is written, while an agent or anything else
// may run in the tab.
func TestHostMoveClosesNoTabSomethingMayRunIn3903(t *testing.T) {
	for name, set := range map[string]func(*toPlatformWorld){
		"something besides the shell runs in it": func(w *toPlatformWorld) { w.procs.busyTab = true },
		"Orca still names an agent in it":        func(w *toPlatformWorld) { w.procs.leftAgent = "codex" },
		"an agent was started again": func(w *toPlatformWorld) {
			census, after := hostMoveCensus, 0
			hostMoveCensus = func(ctx context.Context, dir string) (int, error) {
				n, err := census(ctx, dir)
				if len(w.procs.stoppedDirs()) > 0 {
					if after++; after > 1 {
						return 1, err
					}
				}
				return n, err
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newToPlatformWorld(t, false)
			w.leaveTab(stoppedScreen(t, "codex-killed"), true)
			set(w)
			receipt := filepath.Join(t.TempDir(), "r.json")
			_, err := w.run(w.sourceArgs("--repo", "owner/repo", "--receipt-out", receipt, "--yes")...)
			if exitcode.FromError(err) != exitcode.Conflict {
				t.Fatalf("exit %d: %v", exitcode.FromError(err), err)
			}
			if got := w.procs.closedTabs(); len(got) != 0 {
				t.Fatalf("closed %q", got)
			}
			if receiptWritten(receipt) {
				t.Fatal("a receipt was written")
			}
			if !w.platform.held || !w.platform.assigned["orca1"] {
				t.Fatalf("held %t assigned %v: an agent stopped here must stay held and assigned", w.platform.held, w.platform.assigned)
			}
		})
	}
}

// A tab that shows no agent is somebody's own. It is left, and named, since the
// source's sweep may report it as locked.
func TestHostMoveLeavesATabThatShowsNoAgent3903(t *testing.T) {
	w := newToPlatformWorld(t, false)
	w.procs.agents = 0
	w.leaveTab([]string{"  PID USER      COMMAND", "    1 root      init"}, true)
	streams, out, errOut := output.Test()
	if _, err := w.runWith(streams, out, "orca1", "m1", w.sourceArgs("--repo", "owner/repo", "--yes")...); err != nil {
		t.Fatal(err)
	}
	if got := w.procs.closedTabs(); len(got) != 0 {
		t.Fatalf("closed %q", got)
	}
	if !strings.Contains(errOut.String(), "term_iris") {
		t.Fatalf("the tab is not named: %s", errOut)
	}
}

// The terminal the run saw its agent in is closed whatever is left on its screen.
func TestHostMoveClosesTheAgentsOwnTabWhateverItShows3903(t *testing.T) {
	w := newToPlatformWorld(t, false)
	w.leaveTab([]string{"^C^C garbled"}, true)
	w.sourceThenTarget(t)
	if got := w.procs.closedTabs(); !slices.Equal(got, []string{closedIris}) {
		t.Fatalf("closed %q", got)
	}
}

// BLIND F1 at d866bd30: the target's repair runs after the last census and
// before the launch, with the mark off. It finds no binding, so it launches
// nothing beside the move's own agent.
func TestHostMoveRepairBetweenTheCensusAndTheLaunch3903(t *testing.T) {
	for name, stale := range map[string]bool{"a binding an earlier move left": true, "no binding": false} {
		t.Run(name, func(t *testing.T) {
			w := newToPlatformWorld(t, false)
			receipt := filepath.Join(t.TempDir(), "r.json")
			if _, err := w.run(w.sourceArgs("--repo", "owner/repo", "--receipt-out", receipt, "--yes")...); err != nil {
				t.Fatal(err)
			}
			if stale {
				leftBinding(t, w.target.tree, w.url)
			}
			repair := &targetRepair{t: t, url: w.url, tree: w.target.tree, journal: moveJournal{}}
			launch, ran := hostMoveLaunch, 0
			hostMoveLaunch = func(ctx context.Context, c *hostpoller.Config, s hostpoller.OrcaLaunchSpec) error {
				if w.platform.held {
					t.Error("the mark is still on: not the window")
				}
				repair.run()
				repair.run()
				ran++
				return launch(ctx, c, s)
			}
			w.targetRun(t, receipt)
			if ran != 1 || repair.launches != 0 {
				t.Fatalf("the move launched %d, the repair %d", ran, repair.launches)
			}
		})
	}
}
