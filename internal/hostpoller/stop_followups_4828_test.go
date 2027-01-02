//go:build linux

package hostpoller

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
)

// cli#4828: the follow-ups of cli#4809. Each row below is pinned by a mutant: the behaviour it names, removed, turns it red.

// stopLogs collects the poller's own log events.
func stopLogs(p *Poller) *[]Event {
	var logs []Event
	var mu sync.Mutex
	p.emit = func(e Event) { mu.Lock(); logs = append(logs, e); mu.Unlock() }
	return &logs
}

func stoppedWith(logs []Event, kind string) []Event {
	var out []Event
	for _, e := range logs {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// (1) A reply belongs to one stop: a failed close and then a successful one must not log the first's reply for the second.
func TestStaleCloseReplyIsNotLoggedForALaterStop4828(t *testing.T) {
	const reply = "orca: close refused (stale4828)"
	p, srv, _ := testPoller(t)
	logs := stopLogs(p)
	withStop(p, StopOnEndAlways)
	closes := 0
	agent := &OrcaAgent{handle: "term-1", done: make(chan struct{}), unclosed: true, l: OrcaLauncher{Run: func(context.Context, []string) (int, string, string) {
		closes++
		if closes == 1 {
			return 1, "", reply
		}
		return 0, "", ""
	}}}
	p.trackAgent("id-iris", "repo/iris", agent)
	p.agentSessions["id-iris"] = "sess1"
	p.bound = func(string) delivery.Binding { return delivery.Binding{WorkerID: "id-iris", SessionID: "sess1"} }
	first, second := stopOp(IssuedByUser), stopOp(IssuedByUser)
	first.ID, second.ID = "stop-a", "stop-b"
	srv.batches = [][]Operation{{first}, {second}}
	step(t, p)
	if got := stoppedWith(*logs, "stop-close-reply"); len(got) != 1 || !strings.Contains(got[0].Detail, reply) {
		t.Fatalf("the failed close must log its reply once: %+v", got)
	}
	step(t, p)
	if closes != 2 {
		t.Fatalf("the second stop did not close the terminal again (%d closes)", closes)
	}
	if got := stoppedWith(*logs, "stop-close-reply"); len(got) != 1 {
		t.Errorf("the successful close logged the failed one's reply again: %+v", got)
	}
	if a := agent.CloseReply(); a != "" {
		t.Errorf("a successful stop left the last reply behind: %q", a)
	}
}

// (1) The reply is logged as one bounded line.
func TestLoggedCloseReplyIsOneBoundedLine4828(t *testing.T) {
	got := boundedLogText("bad\r\nline\x1b[31m\x00 tail\u2028more")
	for _, c := range []string{"\n", "\r", "\x1b", "\x00", "\u2028"} {
		if strings.Contains(got, c) {
			t.Errorf("%q still holds control character %q", got, c)
		}
	}
	if got := boundedLogText("a\u202eb\u200bc"); got != "a b c" {
		t.Errorf("bidi and zero-width characters survive in %q", got)
	}
	long := boundedLogText(strings.Repeat("é", 500))
	if len(long) > maxLoggedReply+len("... (truncated)") || !strings.HasSuffix(long, "(truncated)") || strings.ContainsRune(long, '\uFFFD') {
		t.Errorf("a long reply was logged at %d bytes: %q", len(long), long)
	}
	if boundedLogText("plain reply") != "plain reply" {
		t.Error("a plain reply changed")
	}
	p, srv, _ := testPoller(t)
	logs := stopLogs(p)
	withStop(p, StopOnEndAlways)
	agent := &OrcaAgent{handle: "term-1", done: make(chan struct{}), unclosed: true, l: OrcaLauncher{Run: func(context.Context, []string) (int, string, string) {
		return 1, "", "line one\nline two \x1b[31m" + strings.Repeat("x", 1000)
	}}}
	p.trackAgent("id-iris", "repo/iris", agent)
	p.agentSessions["id-iris"] = "sess1"
	p.bound = func(string) delivery.Binding { return delivery.Binding{WorkerID: "id-iris", SessionID: "sess1"} }
	srv.batches = [][]Operation{{stopOp(IssuedByUser)}}
	step(t, p)
	rows := stoppedWith(*logs, "stop-close-reply")
	if len(rows) != 1 {
		t.Fatalf("the failed close must log its reply (the log call is pinned): %+v", rows)
	}
	if strings.ContainsAny(rows[0].Detail, "\n\x1b") || len(rows[0].Detail) > 400 {
		t.Errorf("the logged reply is not one bounded line: %q", rows[0].Detail)
	}
}

// (2) Past the 16-process cap a process that did not stop still keeps the stop unconfirmed, and the failure stays local.
func TestStopPastTheCapKeepsTheStopUnconfirmed4828(t *testing.T) {
	p, _, host := testPoller(t)
	logs := stopLogs(p)
	p.bound = func(string) delivery.Binding { return delivery.Binding{WorkerID: "id-iris", SessionID: "sess1"} }
	for i := 0; i < 20; i++ {
		pid := 6000 + i
		s := AgentStop{PID: pid, Stopped: true, Detail: "terminated pid " + strconv.Itoa(pid) + " (claude)", Local: "terminated pid " + strconv.Itoa(pid) + " (" + plantedArgv4809 + ")"}
		if i == 17 {
			s = AgentStop{PID: pid, Stopped: false, Detail: "pid " + strconv.Itoa(pid) + " (claude) did not exit", Local: "pid " + strconv.Itoa(pid) + " (" + plantedArgv4809 + ") did not exit: EPERM-4828"}
		}
		host.stops = append(host.stops, s)
	}
	op := stopOp(IssuedByPlatform)
	p.workerRefs["id-iris"] = "iris"
	ref, w, ok := p.workerRef(op)
	if !ok {
		t.Fatal("no worker ref")
	}
	said, confirmed := p.stopWorkerProcess(context.Background(), op, ref, w, "sess1", nil)
	if confirmed {
		t.Error("a process past the cap that did not stop was reported confirmed")
	}
	if !strings.Contains(said, "and 4 more") || strings.Contains(said, "pid 6017") || strings.Contains(said, "EPERM-4828") {
		t.Errorf("the report must count the omitted ones and carry no detail of the failure: %q", said)
	}
	noLeaks4809(t, "the report", said)
	kept := false
	for _, e := range stoppedWith(*logs, "stop-reported-omitted") {
		if strings.Contains(e.Detail, "pid 6017") && strings.Contains(e.Detail, "EPERM-4828") {
			kept = true
		}
	}
	if !kept {
		t.Error("the failure kind of the omitted process is not in the host's own log")
	}
	// The same 20, all stopped: the cap alone never makes a stop unconfirmed.
	for i := range host.stops {
		host.stops[i].Stopped = true
	}
	if _, confirmed := p.stopWorkerProcess(context.Background(), op, ref, w, "sess1", nil); !confirmed {
		t.Error("twenty stopped processes past the cap read as unconfirmed")
	}
}

// (3) The reported worktree is a name token, whatever the display name; a worktree's directory is never in the report.
func TestReportedWorktreeIsASanitizedToken4828(t *testing.T) {
	for in, want := range map[string]string{
		"repo/iris":                   "repo/iris",
		"acme/repo@v1+x":              "acme/repo@v1+x",
		"My Repo/iris":                "My_Repo/iris",
		"re po\n--token=abc/tree":     "re_po_--token_abc/tree",
		"/home/alice/secret":          "unnamed",
		"é/x":                         "unnamed",
		"":                            "unnamed",
		"a/../b":                      "unnamed",
		strings.Repeat("a", 500):      strings.Repeat("a", 64),
		"repo\x1b[31m/x":              "repo__31m/x",
		"..":                          "unnamed",
		strings.Repeat("a", 63) + "/": "unnamed",
	} {
		if got := reportedWorktree(in); got != want {
			t.Errorf("reportedWorktree(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWorkerEndReportNamesTheWorktreeNotItsDirectory4828(t *testing.T) {
	p, srv, host := testPoller(t)
	withStop(p, StopOnEndAlways)
	p.bound = func(string) delivery.Binding { return delivery.Binding{WorkerID: "id-iris", SessionID: "sess1"} }
	dir := p.config().WorktreePath("repo/iris")
	host.stops = []AgentStop{{PID: 7, Stopped: true, Detail: "terminated pid 7 (claude)"}}
	srv.batches = [][]Operation{{stopOp(IssuedByPlatform)}}
	step(t, p)
	r := only(t, srv)
	if !strings.Contains(r.reason, "in worktree repo/iris: ") {
		t.Errorf("the report must name the worktree token: %q", r.reason)
	}
	if strings.Contains(r.reason, dir) || strings.Contains(r.reason, strings.TrimSuffix(dir, "repo/iris")) {
		t.Errorf("the worktree's directory %q is in the report: %q", dir, r.reason)
	}
}

func TestWorkerEndReportSanitizesAFreeFormDisplayName4828(t *testing.T) {
	p, srv, host := testPoller(t)
	withStop(p, StopOnEndAlways)
	const name = "My Repo\x1b[31m/iris"
	w := p.startCfg.Workers["iris"]
	w.Worktrees = []string{name}
	p.startCfg.Workers["iris"] = w
	p.bound = func(string) delivery.Binding { return delivery.Binding{WorkerID: "id-iris", SessionID: "sess1"} }
	host.stops = []AgentStop{{PID: 7, Stopped: true, Detail: "terminated pid 7 (claude)"}}
	srv.batches = [][]Operation{{stopOp(IssuedByPlatform)}}
	step(t, p)
	r := only(t, srv)
	if strings.Contains(r.reason, "\x1b") || strings.Contains(r.reason, "My Repo") || !strings.Contains(r.reason, "in worktree My_Repo__31m/iris: ") {
		t.Errorf("a free-form display name must be reported as a token: %q", r.reason)
	}
}

// (4) A census that finds 1000 agents: the request that reaches the server, and the sweep's own record, carry 16 ids and a count; the
// host's own log carries all of them.
func TestWorkerEndRequestBoundsTheAgentlessPidList4828(t *testing.T) {
	pids := make([]int, 1000)
	for i := range pids {
		pids[i] = 10000 + i
	}
	p, srv, _ := agentlessEndPoller(t, &censusStub{obs: hostrelaunch.Observation{Proven: true, PIDs: pids}})
	logs := stopLogs(p)
	step(t, p)
	r := only(t, srv)
	if !strings.Contains(r.reason, "10015") || strings.Contains(r.reason, "10016") || strings.Contains(r.reason, "10999") || !strings.Contains(r.reason, "and 984 more") {
		t.Errorf("the request must list 16 ids and count the rest: %q", r.reason)
	}
	if len(r.reason) > 1000 {
		t.Errorf("the request reason is %d bytes", len(r.reason))
	}
	all := false
	for _, e := range stoppedWith(*logs, "agent-absent-unproven") {
		all = all || strings.Contains(e.Detail, "10999")
	}
	if !all {
		t.Error("the full pid list is not in the host's own log")
	}
}

func TestSweepBoundsTheAgentlessPidListItRecords4828(t *testing.T) {
	pids := make([]int, 1000)
	for i := range pids {
		pids[i] = 10000 + i
	}
	f := newAgentlessFixture(t, stoppedRow("still-open"))
	f.census.obs = hostrelaunch.Observation{Proven: true, PIDs: pids}
	var events []Event
	f.p.emit = func(e Event) { events = append(events, e) }
	f.sweep(t)
	if len(f.ends) != 0 {
		t.Fatalf("a census that found agents ended a session: %+v", f.ends)
	}
	seen := false
	for _, e := range events {
		if e.Kind != "agentless-end" {
			continue
		}
		seen = true
		if !strings.Contains(e.Detail, "and 984 more") || strings.Contains(e.Detail, "10016") || strings.Contains(e.Detail, "10999") {
			t.Errorf("the sweep's record must list 16 ids and count the rest: %q", e.Detail)
		}
	}
	if !seen {
		t.Fatal("the sweep recorded no agentless-end event")
	}
	// A skipped sweep writes no report line (its one record is the event above); if a line appears it must not carry the list.
	for _, l := range f.lines() {
		if strings.Contains(l.Reason, "10016") || strings.Contains(l.Reason, "10999") {
			t.Errorf("the sweep report carries the list: %+v", l)
		}
	}
}

// (3) Every arm that reports a worktree by name reports the token, not the raw display name: the refusals, the failed look, and the
// empty look. Each arm is its own row; the raw name is in none of the reported reasons.
func TestEveryReportedWorktreeArmSanitizesTheName4828(t *testing.T) {
	const name = "My Repo\x1b[31m/iris"
	const want = "My_Repo__31m/iris"
	arms := map[string]func(p *Poller, host *fakeHost){
		"binding unusable": func(p *Poller, _ *fakeHost) {
			p.bound = func(string) delivery.Binding { return delivery.Binding{Unusable: true} }
		},
		"bound to another worker": func(p *Poller, _ *fakeHost) {
			p.bound = func(string) delivery.Binding { return delivery.Binding{WorkerID: "id-other", SessionID: "sess1"} }
		},
		"bound to another session": func(p *Poller, _ *fakeHost) {
			p.bound = func(string) delivery.Binding { return delivery.Binding{WorkerID: "id-iris", SessionID: "other"} }
		},
		"directory did not resolve": func(p *Poller, _ *fakeHost) {
			c := p.config()
			c.platform, c.paths = true, map[string]string{}
		},
		"the look failed": func(_ *Poller, host *fakeHost) { host.stopErr = errors.New("permission denied") },
		"nothing found":   func(*Poller, *fakeHost) {},
	}
	for arm, set := range arms {
		p, srv, host := testPoller(t)
		withStop(p, StopOnEndAlways)
		w := p.startCfg.Workers["iris"]
		w.Worktrees = []string{name}
		p.startCfg.Workers["iris"] = w
		p.bound = func(string) delivery.Binding { return delivery.Binding{WorkerID: "id-iris", SessionID: "sess1"} }
		set(p, host)
		srv.batches = [][]Operation{{stopOp(IssuedByPlatform)}}
		step(t, p)
		r := only(t, srv)
		if !strings.Contains(r.reason, want) {
			t.Errorf("%s: the report must name the worktree as %q: %q", arm, want, r.reason)
		}
		if strings.Contains(r.reason, "My Repo") || strings.Contains(r.reason, "\x1b") {
			t.Errorf("%s: the raw display name reached the report: %q", arm, r.reason)
		}
	}
}
