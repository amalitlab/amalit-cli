//go:build linux

package hostpoller

import (
	"context"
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

// Seven outcomes of stopAgentGroupWith (not every one: the boot-clock failure and the failed signals are not driven here) report pid and program name only, and keeps the planted command line in Local.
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

// The program name is a base name and nothing else: an argument, a path with a space, a control character or any other character
// reads "unnamed", and the name is length-bounded.
func TestReportedProgramIsABoundedBaseName4809(t *testing.T) {
	for in, want := range map[string]string{
		"claude":                            "claude",
		"codex":                             "codex",
		"/usr/local/bin/claude":             "claude",
		"C:\\Users\\alice\\bin\\claude.exe": "claude.exe",
		"claude --token=ghp_PLANTED4809":    "unnamed",
		"claude\t--token=abc":               "unnamed",
		"claude\n--token=abc":               "unnamed",
		"claude\x00--token=abc":             "unnamed",
		"cla\x1b[31mude":                    "unnamed",
		"/home/alice/My Tools/claude":       "unnamed",
		"claude=ghp_X":                      "unnamed",
		"":                                  "unnamed",
		"/":                                 "unnamed",
	} {
		if got := reportedProgram(in); got != want {
			t.Errorf("reportedProgram(%q) = %q, want %q", in, got, want)
		}
	}
	if got := reportedProgram(strings.Repeat("x", 500)); len(got) != 32 {
		t.Errorf("a 500-byte name was reported at %d bytes, want 32", len(got))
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

// boundedPIDs lists the first 16 ids and counts the rest, exactly.
func TestBoundedPIDs4809(t *testing.T) {
	mk := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = strconv.Itoa(10000 + i)
		}
		return out
	}
	if got, want := boundedPIDs(mk(16)), strings.Join(mk(16), ", "); got != want {
		t.Errorf("16 ids = %q, want them all", got)
	}
	if got, want := boundedPIDs(mk(17)), strings.Join(mk(16), ", ")+" and 1 more"; got != want {
		t.Errorf("17 ids = %q, want %q", got, want)
	}
	if got := boundedPIDs(mk(1000)); !strings.HasSuffix(got, " and 984 more") || strings.Contains(got, "10999") || len(got) > 200 {
		t.Errorf("1000 ids = %q", got)
	}
}

// The census proof's reported Detail is bounded and its host-only Local text lists every pid (the worker.end path logs Local).
func TestAbsenceProofBoundsTheReportedProcessList4809(t *testing.T) {
	pids := make([]int, 1000)
	for i := range pids {
		pids[i] = 10000 + i
	}
	p, _, _ := testPoller(t)
	census := &censusStub{obs: hostrelaunch.Observation{Proven: true, PIDs: pids}}
	proof := p.proveAgentAbsent(context.Background(), census.probe, []string{t.TempDir()})
	if !proof.Found || !strings.Contains(proof.Detail, "and 984 more") || strings.Contains(proof.Detail, "10999") {
		t.Errorf("the reported detail must list 16 ids and say 984 more: %q", proof.Detail)
	}
	if !strings.Contains(proof.Local, "10999") || strings.Contains(proof.Local, "more") {
		t.Errorf("the host-only text must list every pid: %q", proof.Local)
	}
}

// worker.end reports at most 16 stopped processes, and the host's own log names every one.
func TestWorkerEndReportBoundsTheStoppedProcesses4809(t *testing.T) {
	p, srv, host := testPoller(t)
	var logs []Event
	p.emit = func(e Event) { logs = append(logs, e) }
	withStop(p, StopOnEndAlways)
	p.bound = func(string) delivery.Binding { return delivery.Binding{WorkerID: "id-iris", SessionID: "sess1"} }
	for i := 0; i < 20; i++ {
		pid := 5000 + i
		host.stops = append(host.stops, AgentStop{PID: pid, Stopped: true, Detail: "terminated pid " + strconv.Itoa(pid) + " (claude)", Local: "terminated pid " + strconv.Itoa(pid) + " (" + plantedArgv4809 + ")"})
	}
	srv.batches = [][]Operation{{stopOp(IssuedByPlatform)}}
	step(t, p)
	r := only(t, srv)
	if !strings.Contains(r.reason, "pid 5015 (claude)") || strings.Contains(r.reason, "pid 5016") || !strings.Contains(r.reason, "and 4 more") {
		t.Errorf("the report must name 16 processes and say 4 more: %q", r.reason)
	}
	noLeaks4809(t, "the report", r.reason)
	omitted := 0
	for _, e := range logs {
		if e.Kind == "stop-reported-omitted" && strings.Contains(e.Detail, plantedArgv4809) {
			omitted++
		}
	}
	if omitted != 4 {
		t.Errorf("the host's own log names %d of the 4 omitted processes", omitted)
	}
}

// The launched agent's stop: the reported text says the close failed and holds none of the reply; the reply is kept for the log.
func TestOrcaCloseFailureKeepsItsReplyOffTheReport4809(t *testing.T) {
	const reply = "orca: cannot close terminal in /home/alice/secret-tree: token=ghp_PLANTED4809"
	for name, authorize := range map[string]Authorize{
		"no authorize":   nil,
		"with authorize": func() (func(), bool) { return func() {}, true },
	} {
		a := &OrcaAgent{handle: "term-1", pid: 1, done: make(chan struct{}), l: OrcaLauncher{Run: func(context.Context, []string) (int, string, string) { return 1, "", reply }}}
		stopped, detail := a.TerminateWith(authorize)
		if stopped {
			t.Fatalf("%s: a failed close reads as stopped", name)
		}
		noLeaks4809(t, name, detail)
		if strings.Contains(detail, "orca:") || strings.Contains(detail, "token=") {
			t.Errorf("%s: the reported text %q carries the reply", name, detail)
		}
		if a.CloseReply() != reply {
			t.Errorf("%s: the host's own text lost the reply: %q", name, a.CloseReply())
		}
	}
	unclosed := &OrcaAgent{handle: "term-2", done: make(chan struct{}), unclosed: true, l: OrcaLauncher{Run: func(context.Context, []string) (int, string, string) { return 1, "", reply }}}
	if _, detail := unclosed.TerminateWith(nil); strings.Contains(detail, "token=") {
		t.Errorf("the unclosed launch's reported text carries the reply: %q", detail)
	}
}
