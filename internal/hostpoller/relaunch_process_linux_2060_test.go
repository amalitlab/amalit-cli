//go:build linux

package hostpoller

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/hostrelaunch"
)

// A private PTY adapter executes the real fixed command; only its own process
// set is the fixture's census authority. Kernel pidfd/tty/exec identity is real.
// This does not claim the independent container/real-Orca acceptance leg.
func TestPeriodicRelaunchPinsRealProcessInPlainDirectory2060(t *testing.T) {
	p, made, zeros := runRelaunchPin2060(t, 3*time.Second, readProcCmdline)
	assertRelaunchPinned2060(t, p, made, *zeros)
}

// An empty read of the launched process's cmdline is what the kernel shows
// while it is in execve. The fixture must treat it as "still starting" and let
// the wait loop poll again, not as a proof that ends the wait (#3932).
func TestPeriodicRelaunchPinsRealProcessAfterEmptyCmdlineRead3932(t *testing.T) {
	empty := 2 // the first reads of the launched process land in the exec window
	p, made, zeros := runRelaunchPin2060(t, 3*time.Second, func(pid int) ([]byte, error) {
		if empty > 0 {
			empty--
			return nil, nil
		}
		return readProcCmdline(pid)
	})
	if empty != 0 {
		t.Fatalf("injected empty reads left: %d", empty)
	}
	assertRelaunchPinned2060(t, p, made, *zeros)
}

// A process whose cmdline never becomes readable ends unverified within the
// existing bound; the fixture must not report it as proven with a PID.
func TestPeriodicRelaunchNeverReadableProcessStaysUnverified3932(t *testing.T) {
	var reads atomic.Int64
	p, made, _ := runRelaunchPin2060(t, 600*time.Millisecond, func(int) ([]byte, error) { reads.Add(1); return nil, nil })
	if made == nil {
		t.Fatal("no real agent launched")
	}
	// The wait polls every 25ms for 600ms (about 24 reads). Reaching the bound
	// is proven by a loose lower bound: an exit on the first unproven read
	// makes one or two reads. Ticks may be dropped on a loaded runner, so the
	// floor leaves wide margin and is never an exact count.
	if n := reads.Load(); n < 5 {
		t.Fatalf("polling stopped after %d post-launch reads, before its timeout", n)
	}
	defer func() { _, _ = made.Terminate() }()
	if p.agents["id-iris"] == made {
		t.Fatal("a process that never became readable was recorded as verified")
	}
}

// A fatal assertion between the launch and the callers' defers must not leave
// the agent running: the cleanup registered at launch ends it. t.Skip leaves
// the subtest through the same Goexit path as t.Fatal, without failing.
func TestRelaunchPinCleanupTerminatesAgentOnEarlyExit3943(t *testing.T) {
	// The fixture's own adapter kills its process groups at the end of the
	// test, which would mask a missing cleanup, so the agent is observed from a
	// cleanup registered just before the termination cleanup: it runs right
	// after it and before the adapter's kill.
	var stopped bool
	t.Run("early exit", func(t *testing.T) {
		observe := func(t *testing.T, a Agent) {
			t.Cleanup(func() {
				select {
				case <-a.Done():
					stopped = true
				case <-time.After(3 * time.Second):
				}
			})
		}
		_, made, _ := runRelaunchPin2060(t, 3*time.Second, readProcCmdline, observe)
		if made == nil {
			t.Fatal("no real agent launched")
		}
		t.Skip("simulated fatal assertion right after the launch")
	})
	if !stopped {
		t.Fatal("agent still running after its test ended")
	}
}

func readProcCmdline(pid int) ([]byte, error) {
	return os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
}

func runRelaunchPin2060(t *testing.T, postLaunchWait time.Duration, readCmdline func(pid int) ([]byte, error), beforeCleanup ...func(*testing.T, Agent)) (*Poller, Agent, *int) {
	t.Helper()
	p, _, _ := testPoller(t)
	dir := p.startCfg.WorktreePath("repo/iris")
	if err := os.MkdirAll(filepath.Join(dir, ".hadron-team"), 0700); err != nil {
		t.Fatal(err)
	}
	binding := map[string]string{"workerId": "id-iris", "sessionId": "still-open", "appId": "app-id", "server": "https://private.invalid"}
	raw, _ := json.Marshal(binding)
	if err := os.WriteFile(filepath.Join(dir, ".hadron-team", "hadron-team-session.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	bins := t.TempDir()
	agentBin := filepath.Join(bins, "claude")
	launcherBin := filepath.Join(bins, "slow-launch")
	if err := os.WriteFile(agentBin, []byte("#!/bin/sh\ntrap 'exit 0' TERM INT\nwhile :; do sleep 1; done\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(launcherBin, []byte("#!/bin/sh\nsleep 0.15\nexec "+shq(agentBin)+" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	orcaWorker(p, filepath.Join(t.TempDir(), "disk"), LauncherProfile{Family: "claude", Mode: ModeLong, Account: "private"}, AccountProfile{Bin: launcherBin})
	adapter := newFakeOrca(t)
	launcher := orcaLauncherFor(t, adapter)
	var made Agent
	p.EnableOrcaLaunch(func(ctx context.Context, s OrcaLaunchSpec) (Agent, error) {
		a, err := launcher.Launch(ctx, s)
		if a != nil {
			made = a
			for _, hook := range beforeCleanup {
				hook(t, a) // runs after the termination cleanup below (LIFO)
			}
			// Registered at creation so a fatal assertion before the callers'
			// own defers still ends the process (Terminate is idempotent).
			t.Cleanup(func() { _, _ = a.Terminate() })
			return a, err
		}
		return nil, err
	}, ConfigProfiles{Cfg: p.startCfg})
	source := &loopSource2060{snapshot: RelaunchSnapshot{AppID: "app-id", HostID: "h1", Server: "https://private.invalid", SweepMode: "APPLY", Workers: []RelaunchWorker{{WorkerID: "id-iris", Family: "claude", Desired: "RUNNING", Reason: "LONG_LIVED", SessionID: "still-open", Worktrees: []string{"repo/iris"}}}}}
	startupZeros := 0
	deps := RelaunchDependencies{Source: source, Ready: func(context.Context) error { return nil }, PostLaunchWait: postLaunchWait,
		Probe: func(_ context.Context, _ hostrelaunch.Target) (hostrelaunch.Observation, error) {
			out := hostrelaunch.Observation{Proven: true, PIDs: []int{}}
			if made == nil {
				return out, nil
			}
			raw, err := readCmdline(made.PID())
			if err != nil {
				return hostrelaunch.Observation{}, err
			}
			args, ok := argvFromCmdline(raw)
			if !ok {
				startupZeros++ // mid-exec: still starting, so keep waiting
				return out, nil
			}
			if agentBase(args) != "" {
				out.PIDs = []int{made.PID()}
			} else {
				startupZeros++
			}
			return out, nil
		}}
	if err := p.EnableRelaunch(deps); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := p.Step(context.Background()); err != nil {
			t.Fatal(err)
		}
		p.Wait()
	}
	return p, made, &startupZeros
}

func assertRelaunchPinned2060(t *testing.T, p *Poller, made Agent, startupZeros int) {
	t.Helper()
	if made == nil {
		t.Fatal("no real agent launched")
	}
	defer func() { _, _ = made.Terminate() }()
	dir := p.startCfg.WorktreePath("repo/iris")
	if p.agents["id-iris"] != made || p.agentSessions["id-iris"] != "still-open" {
		t.Fatal("real launch was not verified/tracked")
	}
	if startupZeros == 0 {
		t.Fatal("cold exec window was not exercised")
	}
	record := p.state.recordedAgent("id-iris")
	if record.PID != made.PID() || record.Start == "" {
		t.Fatalf("pinned identity not persisted: %+v", record)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		t.Fatal("fixture unexpectedly needs Git")
	}
}
