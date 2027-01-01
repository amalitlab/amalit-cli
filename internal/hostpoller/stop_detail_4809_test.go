//go:build linux

package hostpoller

import (
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
)

// cli#4809 (QAUJ = B): a stop report sent to the server carries process ids and the program's name only. The rendered, redacted argv
// (WorktreeAgent.Display) stays on the host: in AgentStop.Local, for the host's own log and terminal.

const plantedArgv4809 = "/home/alice/.local/bin/claude --token=ghp_PLANTED4809 --dir /home/alice/secret-tree"

// reportLeaks4809 are the strings a reported stop text must not hold: the planted command line's pieces.
var reportLeaks4809 = []string{"/home/alice", "ghp_PLANTED4809", "--token", "--dir", "secret-tree", ".local/bin", plantedArgv4809}

func noLeaks4809(t *testing.T, where, text string) {
	t.Helper()
	for _, leak := range reportLeaks4809 {
		if strings.Contains(text, leak) {
			t.Errorf("%s: the reported text %q must not carry %q", where, text, leak)
		}
	}
}

// Every outcome of stopAgentGroupWith reports pid and program name only, and keeps the planted command line in Local.
func TestReportedStopDetailHoldsNoCommandLine4809(t *testing.T) {
	patientKillWait(t)
	root, elsewhere := t.TempDir(), t.TempDir()
	loop := "#!/bin/sh\nwhile :; do sleep 1; done\n"
	agentAt := func(dir, script string, ticks bool) WorktreeAgent {
		c := spawnAgent(t, dir, script)
		a := WorktreeAgent{PID: c.Process.Pid, Display: plantedArgv4809, Base: "claude", StartTicks: 1}
		if ticks {
			a.StartTicks = startTicks(t, c.Process.Pid)
		}
		return a
	}
	control := LinuxProcessControl{}
	run := func(name string, a WorktreeAgent, f func(WorktreeAgent) AgentStop) {
		s := f(a)
		want := "pid " + strconv.Itoa(a.PID) + " (claude)"
		if !strings.Contains(s.Detail, want) {
			t.Errorf("%s: detail %q does not name %q", name, s.Detail, want)
		}
		noLeaks4809(t, name, s.Detail)
		if !strings.Contains(s.HostText(), plantedArgv4809) {
			t.Errorf("%s: the host-only text %q must keep the command line", name, s.HostText())
		}
		if s.Detail == s.HostText() {
			t.Errorf("%s: the reported and the host-only text are the same, so the command line reached the report", name)
		}
	}
	run("reused pid", agentAt(root, loop, false), func(a WorktreeAgent) AgentStop {
		return stopAgentGroup(a, root, time.Second, nil)
	})
	run("could not pin", agentAt(root, loop, false), func(a WorktreeAgent) AgentStop {
		return stopAgentGroupWith(a, root, time.Second, nil, func(int) (ProcessHandle, error) { return nil, syscall.EPERM }, control.Now)
	})
	run("already exited", agentAt(root, loop, false), func(a WorktreeAgent) AgentStop {
		return stopAgentGroupWith(a, root, time.Second, nil, func(int) (ProcessHandle, error) { return nil, syscall.ESRCH }, control.Now)
	})
	run("left the worktree", agentAt(elsewhere, loop, true), func(a WorktreeAgent) AgentStop {
		return stopAgentGroup(a, root, time.Second, nil)
	})
	run("binding changed", agentAt(root, loop, true), func(a WorktreeAgent) AgentStop {
		return stopAgentGroup(a, root, time.Second, func() (func(), bool) { return nil, false })
	})
	run("terminated", agentAt(root, loop, true), func(a WorktreeAgent) AgentStop {
		s := stopAgentGroup(a, root, 2*time.Second, nil)
		if !s.Stopped || !strings.Contains(s.Detail, "terminated") {
			t.Fatalf("stop = %+v", s)
		}
		return s
	})
	run("killed", agentAt(root, "#!/bin/sh\ntrap '' TERM\nwhile :; do sleep 1; done\n", true), func(a WorktreeAgent) AgentStop {
		s := stopAgentGroup(a, root, 300*time.Millisecond, nil)
		if !s.Stopped || !strings.Contains(s.Detail, "killed") {
			t.Fatalf("stop = %+v", s)
		}
		return s
	})
}

// The program name is a base name, never a path or an argument, and is length-bounded.
func TestReportedProgramIsABoundedBaseName4809(t *testing.T) {
	long := strings.Repeat("x", 500)
	for in, want := range map[string]string{
		"claude":                            "claude",
		"/usr/local/bin/claude":             "claude",
		"claude --token=ghp_PLANTED4809":    "claude",
		"":                                  "unnamed",
		"/":                                 "unnamed",
		"cla\nude\x1b[31m":                  "claude[31m",
		"C:\\Users\\alice\\bin\\claude.exe": "claude.exe",
	} {
		if got := reportedProgram(in); got != want {
			t.Errorf("reportedProgram(%q) = %q, want %q", in, got, want)
		}
	}
	if got := reportedProgram(long); len(got) > 32 {
		t.Errorf("a %d-byte name was reported at %d bytes, want at most 32", len(long), len(got))
	}
}

// The worker.end stop: the report to the server holds the path-free detail, the host's own log holds the command line.
func TestWorkerEndReportsStopWithoutCommandLine4809(t *testing.T) {
	p, srv, host := testPoller(t)
	var logs []Event
	p.emit = func(e Event) { logs = append(logs, e) }
	withStop(p, StopOnEndAlways)
	p.bound = func(string) delivery.Binding { return delivery.Binding{WorkerID: "id-iris", SessionID: "sess1"} }
	host.stops = []AgentStop{{PID: 7, Stopped: true, Detail: "terminated pid 7 (claude), its process group", Local: "terminated pid 7 (" + plantedArgv4809 + "), its process group"}}
	srv.batches = [][]Operation{{stopOp(IssuedByPlatform)}}
	step(t, p)
	r := only(t, srv)
	if !strings.Contains(r.reason, "pid 7 (claude)") {
		t.Fatalf("the report must name the process: %q", r.reason)
	}
	noLeaks4809(t, "the report", r.reason)
	local := false
	for _, e := range logs {
		if strings.Contains(e.Detail, plantedArgv4809) {
			local = true
		}
	}
	if !local {
		t.Errorf("the host's own log lost the command line: %+v", logs)
	}
}

// The agentless end's pid list is bounded in the report and whole in the host's own text.
func TestAgentlessReportBoundsTheProcessList4809(t *testing.T) {
	pids := make([]int, 1000)
	for i := range pids {
		pids[i] = 10000 + i
	}
	f := newAgentlessFixture(t, stoppedRow("still-open"))
	f.census = &censusStub{obs: hostrelaunch.Observation{Proven: true, PIDs: pids}}
	f.p.relaunch.Probe = f.census.probe
	events := eventsOf2816(f.loopFixture2060, "agentless-end")
	f.sweep(t)
	if len(*events) != 1 {
		t.Fatalf("events = %+v", *events)
	}
	d := (*events)[0].Detail
	if !strings.Contains(d, "10000") || !strings.Contains(d, "more") {
		t.Errorf("the report must name the first ids and say how many more: %q", d)
	}
	if strings.Contains(d, "10999") || len(d) > 400 {
		t.Errorf("a thousand pids went into the report (%d bytes): %q", len(d), d)
	}
}
