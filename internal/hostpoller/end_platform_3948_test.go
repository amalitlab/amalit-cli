package hostpoller

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/delivery"
	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// hadron-cli#3948 (C4 of hadron-server#5209): on a host that runs from the platform, worker.end types the CLI's
// built-in end prompt, and the stop follows the worker's lifecycle (cor:agt:050:10).

const (
	irisTree3948 = "/home/u/orca/workspaces/hadron-cli/iris"
	rule3948     = "────────────────────────────────────────────────────────────"
	hint3948     = "  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← for agents"
)

var (
	claudeIdle3948 = []string{"⏺ Done.", "❯ an earlier submitted turn", "✻ Cogitated for 1m 3s", rule3948, "❯ ", rule3948, hint3948}
	claudeBusy3948 = []string{"  ⎿ Tip: Use /btw to ask a quick side question", "  (ctrl+b to run in background)", "✽ Bunning… (5m 55s · ↓ 15.6k tokens)", rule3948, "❯ ", rule3948, hint3948}
	claudeMenu3948 = []string{"Do you want to proceed?", "❯ 1. Yes", "  2. No, and tell Claude what to do differently (esc)"}
)

// terms3948 is an Orca that lists the given terminals and shows one screen for all of them.
type terms3948 struct {
	mu      sync.Mutex
	terms   []orcaterm.Terminal
	tail    []string
	sent    []string
	handles []string
	receipt orcaterm.Receipt
}

func (f *terms3948) List(context.Context) ([]orcaterm.Terminal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]orcaterm.Terminal{}, f.terms...), nil
}

func (f *terms3948) ReadScreen(context.Context, string) *orcaterm.Screen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &orcaterm.Screen{Source: orcaterm.SourceScreen, Tail: f.tail}
}

func (f *terms3948) Send(_ context.Context, handle, text string, _ orcaterm.SendOptions) orcaterm.Receipt {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, text)
	f.handles = append(f.handles, handle)
	return f.receipt
}

func (f *terms3948) prompts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.sent...)
}

func claudeTerm3948(handle, tree string) orcaterm.Terminal {
	fam := "claude"
	return orcaterm.Terminal{Handle: handle, WorktreePath: tree, AgentIdentity: &fam, Connected: true, Writable: true}
}

// source3948 answers each read of the worker's desired row in turn, the last one for every read after.
type source3948 struct {
	mu    sync.Mutex
	reads []read3948
	n     int
}

type read3948 struct {
	rows []RelaunchWorker
	err  error
}

func row3948(lifecycle, desired, reason, session string) read3948 {
	return read3948{rows: []RelaunchWorker{{WorkerID: "id-w-iris", Family: "claude", Lifecycle: lifecycle, Desired: desired, Reason: reason, SessionID: session}}}
}

func (s *source3948) RelaunchSnapshot(context.Context, string) (RelaunchSnapshot, error) {
	return RelaunchSnapshot{}, errors.New("the host-wide read is not this end's")
}

func (s *source3948) RelaunchWorker(context.Context, string, string) (RelaunchSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.reads[len(s.reads)-1]
	if s.n < len(s.reads) {
		r = s.reads[s.n]
	}
	s.n++
	return RelaunchSnapshot{AppID: "app1", HostID: "h1", Workers: r.rows}, r.err
}

func (s *source3948) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

type end3948 struct {
	fx    *platformFixture3237
	terms *terms3948
	src   *source3948
	op    Operation
	took  time.Duration
}

// newEnd3948 is a platform host with Iris's tree resolved, her agent (none launched by this poller: the scan
// path) recorded in it, an idle Claude terminal in the tree, and the waits cut to milliseconds.
func newEnd3948(t *testing.T, reads ...read3948) *end3948 {
	t.Helper()
	fx := newPlatform3237(t, iris3237())
	fx.tree("r1", irisTree3948)
	step(t, fx.p)
	c := *fx.p.config()
	ws := map[string]WorkerConfig{}
	for k, v := range c.Workers {
		ws[k] = v
	}
	w := ws["w-iris"]
	if len(w.End) != 0 || w.StopOnEnd != "" {
		t.Fatalf("a platform worker is built with no end argv and no stop_on_end: %+v", w)
	}
	w.EndWait, w.StopWait = "300ms", "40ms"
	ws["w-iris"] = w
	c.Workers = ws
	fx.p.live.Store(&c)
	fx.p.mu.Lock()
	fx.p.workerRefs["id-w-iris"] = "w-iris"
	fx.p.agentTrees["id-w-iris"] = "hadron-cli/iris"
	fx.p.mu.Unlock()
	fx.p.bound = func(string) delivery.Binding { return delivery.Binding{WorkerID: "id-w-iris", SessionID: "sess1"} }
	fx.host.stops = []AgentStop{{PID: 7, Stopped: true, Detail: "terminated pid 7 (claude), its process group"}}
	tm := &terms3948{terms: []orcaterm.Terminal{claudeTerm3948("term_1", irisTree3948)}, tail: claudeIdle3948, receipt: orcaterm.Receipt{Accepted: true}}
	fx.p.EnableEndPrompt(tm)
	src := &source3948{reads: reads}
	fx.p.relaunch = &RelaunchDependencies{Source: src}
	op := Operation{ID: "e1", Type: OpWorkerEnd, WorkerID: "id-w-iris", Args: map[string]any{"sessionId": "sess1"}}
	fx.srv.mu.Lock()
	fx.srv.notDone[op.ID] = 1
	fx.srv.mu.Unlock()
	return &end3948{fx: fx, terms: tm, src: src, op: op}
}

func (e *end3948) run(t *testing.T) report {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	began := time.Now()
	e.fx.p.workerEnd(ctx, e.op)
	e.took = time.Since(began)
	return only(t, e.fx.srv)
}

func (e *end3948) stops() int {
	e.fx.host.mu.Lock()
	defer e.fx.host.mu.Unlock()
	return len(e.fx.host.stopped)
}

func shortNoTask3948(session string) read3948 {
	return row3948(lifecycleShortLived, desiredStopped, reasonNoOpenTask, session)
}

func TestPlatformEndTypesTheBuiltInPromptAndStopsAShortLivedWorkerOnceItsSessionEnded3948(t *testing.T) {
	e := newEnd3948(t, shortNoTask3948("sess1"), shortNoTask3948(""))
	r := e.run(t)
	if got := e.terms.prompts(); len(got) != 1 || got[0] != builtinEndPrompt {
		t.Fatalf("the built-in end prompt is typed once, got %q", got)
	}
	if e.stops() != 1 {
		t.Fatalf("a short-lived worker whose session ended is stopped; stops=%d (%+v)", e.stops(), r)
	}
	if strings.Contains(r.reason, "no end prompt is configured") {
		t.Errorf("the report no longer says no end prompt is configured: %q", r.reason)
	}
	if !strings.Contains(r.reason, "pid 7") || !strings.Contains(r.reason, "session ended") {
		t.Errorf("the report says the session ended and which process was stopped: %q", r.reason)
	}
	if r.outcome != Failed {
		t.Errorf("the host still ends no session, so it still reports FAILED: %+v", r)
	}
}

func TestTheBuiltInPromptAsksForTheHandoffFirstThenTheEnd3948(t *testing.T) {
	hand := strings.Index(builtinEndPrompt, "handoff")
	end := strings.Index(builtinEndPrompt, "hadron team session end")
	if hand < 0 || end < 0 || hand > end {
		t.Fatalf("the prompt asks for the handoff, then for the session's end (cor:agt:020:10): %q", builtinEndPrompt)
	}
	if strings.ContainsAny(builtinEndPrompt, "\n\r\x1b") {
		t.Errorf("the prompt is one line of plain text: %q", builtinEndPrompt)
	}
}

func TestPlatformEndStopsAWorkerWhoseSessionDidNotEndOnlyOnNoOpenTask3948(t *testing.T) {
	e := newEnd3948(t, shortNoTask3948("sess1"), shortNoTask3948("sess1"))
	r := e.run(t)
	if e.stops() != 1 {
		t.Fatalf("the fresh read says NO_OPEN_TASK: stopped; stops=%d (%+v)", e.stops(), r)
	}
	if !strings.Contains(r.reason, "did not end") {
		t.Errorf("the report says the session did not end: %q", r.reason)
	}
}

func TestPlatformEndLeavesAWorkerRunningWhenTheFreshReadGivesAnotherReason3948(t *testing.T) {
	for name, fresh := range map[string]read3948{
		"holds a task":         row3948(lifecycleShortLived, desiredRunning, reasonHoldsTask, "sess1"),
		"became long-lived":    row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"),
		"became leave-alone":   row3948(lifecycleShortLived, "", reasonLeaveAlone, "sess1"),
		"the read fails":       {err: errors.New("server down")},
		"no row for the host":  {rows: []RelaunchWorker{}},
		"holds a task, ended":  row3948(lifecycleShortLived, desiredRunning, reasonHoldsTask, ""),
		"another session open": row3948(lifecycleShortLived, desiredStopped, reasonNoOpenTask, "sess2"),
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnd3948(t, shortNoTask3948("sess1"), fresh)
			r := e.run(t)
			if e.stops() != 0 {
				t.Fatalf("nothing is stopped; stops=%d (%+v)", e.stops(), r)
			}
			if !strings.Contains(r.reason, "left running") {
				t.Errorf("the report says the process was left running: %q", r.reason)
			}
			if fresh.err == nil && len(fresh.rows) > 0 && fresh.rows[0].Reason != "" && !strings.Contains(r.reason, fresh.rows[0].Reason) && name != "another session open" {
				t.Errorf("the report says why (%s): %q", fresh.rows[0].Reason, r.reason)
			}
		})
	}
}

func TestPlatformEndNeverStopsALeaveAloneWorkerWhateverItsLifecycle3948(t *testing.T) {
	e := newEnd3948(t, row3948(lifecycleShortLived, "", reasonLeaveAlone, "sess1"))
	r := e.run(t)
	if e.stops() != 0 {
		t.Fatalf("a worker marked leave-alone is never stopped: %+v", r)
	}
	if len(e.terms.prompts()) != 1 {
		t.Errorf("the end prompt is still delivered: %q", e.terms.prompts())
	}
	if e.took < 280*time.Millisecond {
		t.Errorf("a leave-alone worker gets the long end wait, not the stop wait: %s", e.took)
	}
	if !strings.Contains(r.reason, reasonLeaveAlone) {
		t.Errorf("the report says why: %q", r.reason)
	}
}

func TestPlatformEndDeliversThePromptToALongLivedWorkerAndNeverStopsIt3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	r := e.run(t)
	if len(e.terms.prompts()) != 1 {
		t.Fatalf("the prompt is delivered: %q", e.terms.prompts())
	}
	if e.stops() != 0 {
		t.Fatalf("a long-lived worker's process is never stopped: %+v", r)
	}
	if e.took < 280*time.Millisecond {
		t.Errorf("a long-lived worker gets the end wait, not the stop wait: %s", e.took)
	}
}

func TestPlatformEndTreatsAnUnknownLifecycleAsLongLived3948(t *testing.T) {
	for name, read := range map[string]read3948{
		"the read fails": {err: errors.New("server down")},
		"no row":         {rows: []RelaunchWorker{}},
		"no lifecycle":   row3948("", desiredStopped, reasonNoOpenTask, ""),
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnd3948(t, read)
			r := e.run(t)
			if e.stops() != 0 {
				t.Fatalf("an unknown lifecycle stops nothing: %+v", r)
			}
			if len(e.terms.prompts()) != 1 {
				t.Errorf("the prompt is still delivered: %q", e.terms.prompts())
			}
			if e.took < 280*time.Millisecond {
				t.Errorf("an unknown lifecycle gets the long-lived end wait: %s", e.took)
			}
		})
	}
}

func TestPlatformEndTypesNothingIntoABusyOrLockedTerminalAndDoesNotStopEarly3948(t *testing.T) {
	for name, tail := range map[string][]string{"busy": claudeBusy3948, "locked": claudeMenu3948} {
		t.Run(name, func(t *testing.T) {
			e := newEnd3948(t, shortNoTask3948("sess1"), shortNoTask3948("sess1"))
			e.terms.tail = tail
			w := e.fx.p.config().Workers["w-iris"]
			w.StopWait = "250ms"
			c := *e.fx.p.config()
			ws := map[string]WorkerConfig{}
			for k, v := range c.Workers {
				ws[k] = v
			}
			ws["w-iris"] = w
			c.Workers = ws
			e.fx.p.live.Store(&c)
			began := time.Now()
			r := e.run(t)
			if len(e.terms.prompts()) != 0 {
				t.Fatalf("nothing is typed into a %s terminal: %q", name, e.terms.prompts())
			}
			if took := time.Since(began); took < 240*time.Millisecond {
				t.Errorf("a prompt that was not typed does not shorten the wait: the stop came after %s", took)
			}
			if e.src.count() != 2 {
				t.Errorf("the lifecycle is read before the wait and again after it, got %d reads", e.src.count())
			}
			if !strings.Contains(r.reason, name) || !strings.Contains(r.reason, "not typed") {
				t.Errorf("the report says the prompt was not typed and why (%s): %q", name, r.reason)
			}
			if e.stops() != 1 {
				t.Errorf("after the full wait the fresh read (NO_OPEN_TASK) stops it; stops=%d", e.stops())
			}
		})
	}
}

// A terminal that is not this worker's: another worktree, or no agent in it.
func TestPlatformEndTypesOnlyIntoTheWorkersOwnAgentTerminal3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.terms.terms = []orcaterm.Terminal{claudeTerm3948("term_other", "/home/u/orca/workspaces/hadron-cli/otto"), {Handle: "term_shell", WorktreePath: irisTree3948, Connected: true, Writable: true}}
	r := e.run(t)
	if len(e.terms.prompts()) != 0 {
		t.Fatalf("no terminal in the worker's tree runs her agent: nothing is typed: %q", e.terms.prompts())
	}
	if !strings.Contains(r.reason, "not typed") {
		t.Errorf("the report says so: %q", r.reason)
	}
}

type termAgent3948 struct {
	exitedAgent3301
	handle string
}

func (a *termAgent3948) Terminal() (string, int, string) { return a.handle, 0, "" }

func TestPlatformEndTypesIntoTheLaunchedAgentsTerminalHandle3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.terms.terms = []orcaterm.Terminal{claudeTerm3948("term_a", irisTree3948), claudeTerm3948("term_b", irisTree3948)}
	e.fx.p.mu.Lock()
	e.fx.p.agents["id-w-iris"] = &termAgent3948{exitedAgent3301: exitedAgent3301{done: make(chan struct{})}, handle: "term_b"}
	e.fx.p.mu.Unlock()
	e.run(t)
	if len(e.terms.handles) != 1 || e.terms.handles[0] != "term_b" {
		t.Fatalf("the prompt goes to the terminal the host launched the agent in: %q", e.terms.handles)
	}
}

func TestPlatformEndSaysWhenTheTerminalRefusedThePrompt3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.terms.receipt = orcaterm.Receipt{Accepted: false, ErrCode: "terminal_not_writable"}
	r := e.run(t)
	if !strings.Contains(r.reason, "not typed") || !strings.Contains(r.reason, "terminal_not_writable") {
		t.Errorf("the report names the refusal: %q", r.reason)
	}
}

// --config mode: the same behaviour and the same report text as before (pinned).
func TestAConfigWorkerWithNoEndPromptStillTypesNothingAndSaysSo3948(t *testing.T) {
	p, srv, host := testPoller(t)
	w := p.startCfg.Workers["iris"]
	w.End = nil
	p.startCfg.Workers["iris"] = w
	tm := &terms3948{terms: []orcaterm.Terminal{claudeTerm3948("term_1", "/x")}, tail: claudeIdle3948, receipt: orcaterm.Receipt{Accepted: true}}
	p.EnableEndPrompt(tm)
	srv.batches = [][]Operation{{endOp()}}
	step(t, p)
	if got := tm.prompts(); len(got) != 0 {
		t.Fatalf("--config mode never types the built-in prompt: %q", got)
	}
	if len(host.prompts) != 0 {
		t.Fatalf("no argv ran: %v", host.prompts)
	}
	if r := only(t, srv); !strings.Contains(r.reason, "no end prompt is configured for this worker") {
		t.Fatalf("the --config report text is unchanged: %q", r.reason)
	}
}

func TestAConfigWorkerWithAnEndArgvStillRunsIt3948(t *testing.T) {
	p, srv, host := testPoller(t)
	tm := &terms3948{terms: []orcaterm.Terminal{claudeTerm3948("term_1", "/x")}, tail: claudeIdle3948, receipt: orcaterm.Receipt{Accepted: true}}
	p.EnableEndPrompt(tm)
	srv.batches = [][]Operation{{endOp()}}
	step(t, p)
	if len(host.prompts) != 1 || len(tm.prompts()) != 0 {
		t.Fatalf("the configured argv runs and the built-in prompt does not: argv=%v typed=%q", host.prompts, tm.prompts())
	}
}

// Two rows of the epic's C4 that shipped with C3 (#3237): a platform worker's disk temp is under the host's
// state directory, and its terminal interface comes from its account (account_tool_3227_test.go).
func TestAPlatformWorkersDiskTempIsUnderTheHostsStateDirectory3948(t *testing.T) {
	c := BuildPlatformConfig("app", PlatformSettings{}, []Assignment{{WorkerID: "w-iris", Workdir: "hadron-cli/iris", Family: "claude"}}, PlatformFacts{HostDir: "/state/hosts/orca1"})
	if got, want := c.Workers["w-iris"].DiskTmp, filepath.Join("/state/hosts/orca1", "tmp", "w-iris"); got != want {
		t.Fatalf("disk temp = %q, want %q", got, want)
	}
}
