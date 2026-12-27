package hostpoller

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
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
	listErr error
	noShot  bool
	// incarnations, when set, is the process id each successive List reports for every terminal.
	incarnations []string
	lists        int
	// afterFirst, when set, mutates every terminal from the second List on.
	afterFirst func(*orcaterm.Terminal)
	// onList runs on every List, with the number of lists made before it.
	onList func(n int)
	// onRead runs once, on the first ReadScreen; onSend runs on every Send, after it is recorded. Both run
	// outside the lock: they let a test act at a point of the end instead of after a sleep (#3972).
	onRead func()
	onSend func()
	read   bool
}

func (f *terms3948) List(context.Context) ([]orcaterm.Terminal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.onList != nil {
		f.onList(f.lists)
	}
	out := append([]orcaterm.Terminal{}, f.terms...)
	if len(f.incarnations) > 0 {
		inc := f.incarnations[min(f.lists, len(f.incarnations)-1)]
		for i := range out {
			out[i].IncarnationID = inc
		}
	}
	if f.afterFirst != nil && f.lists >= 1 {
		for i := range out {
			f.afterFirst(&out[i])
		}
	}
	f.lists++
	return out, nil
}

func (f *terms3948) ReadScreen(context.Context, string) *orcaterm.Screen {
	f.mu.Lock()
	first := !f.read
	f.read = true
	hook := f.onRead
	f.mu.Unlock()
	if first && hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noShot {
		return nil
	}
	return &orcaterm.Screen{Source: orcaterm.SourceScreen, Tail: f.tail}
}

func (f *terms3948) Send(_ context.Context, handle, text string, _ orcaterm.SendOptions) orcaterm.Receipt {
	f.mu.Lock()
	f.sent = append(f.sent, text)
	f.handles = append(f.handles, handle)
	rc, hook := f.receipt, f.onSend
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return rc
}

func (f *terms3948) prompts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.sent...)
}

func claudeTerm3948(handle, tree string) orcaterm.Terminal {
	fam := "claude"
	return orcaterm.Terminal{Handle: handle, WorktreePath: tree, AgentIdentity: &fam, Connected: true, Writable: true, IncarnationID: "inc-1"}
}

// source3948 answers each read of the worker's desired row in turn, the last one for every read after.
type source3948 struct {
	mu    sync.Mutex
	reads []read3948
	n     int
	at    []time.Time
	// onRead runs on each read with its number (1 for the first), outside the lock (#3972).
	onRead func(n int)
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
	r := s.reads[len(s.reads)-1]
	if s.n < len(s.reads) {
		r = s.reads[s.n]
	}
	s.n++
	s.at = append(s.at, time.Now())
	n, hook := s.n, s.onRead
	s.mu.Unlock()
	if hook != nil {
		hook(n)
	}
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
	// agent is the worker's current launched agent; agents is every one installed (the original and any
	// replacement), so stops() counts a stop of any of them (#3972).
	agent  *termAgent3948
	agents []*termAgent3948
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
	// The agent this host launched, in terminal term_1, for session sess1: the one terminal a prompt can be tied to.
	launched := newTermAgent3948("term_1")
	fx.p.mu.Lock()
	fx.p.agents["id-w-iris"] = launched
	fx.p.agentSessions["id-w-iris"] = "sess1"
	fx.p.agentIncarnations["id-w-iris"] = "inc-1"
	fx.p.mu.Unlock()
	src := &source3948{reads: reads}
	fx.p.relaunch = &RelaunchDependencies{Source: src}
	op := Operation{ID: "e1", Type: OpWorkerEnd, WorkerID: "id-w-iris", Args: map[string]any{"sessionId": "sess1"}}
	fx.srv.mu.Lock()
	fx.srv.notDone[op.ID] = 1
	fx.srv.mu.Unlock()
	return &end3948{fx: fx, terms: tm, src: src, op: op, agent: launched, agents: []*termAgent3948{launched}}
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

// stops counts the processes stopped: by the launched agent's own stop, or by the scan.
func (e *end3948) stops() int {
	e.fx.host.mu.Lock()
	n := len(e.fx.host.stopped)
	e.fx.host.mu.Unlock()
	for _, a := range e.agents {
		a.mu.Lock()
		n += a.terminated
		a.mu.Unlock()
	}
	return n
}

// install replaces the worker's launched agent, and keeps stops() counting the stops of the replacement too.
func (e *end3948) install(a *termAgent3948) {
	e.fx.p.mu.Lock()
	e.fx.p.agents["id-w-iris"] = a
	e.fx.p.mu.Unlock()
	e.agent = a
	e.agents = append(e.agents, a)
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
	end := strings.Index(builtinEndPrompt, "amalit team session end")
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

func TestPlatformEndTreatsAnUnknownLifecycleAsLongLivedAndTypesNothing3948(t *testing.T) {
	for name, read := range map[string]read3948{
		"the read fails": {err: errors.New("server down")},
		"no row":         {rows: []RelaunchWorker{}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnd3948(t, read)
			r := e.run(t)
			if e.stops() != 0 {
				t.Fatalf("an unknown lifecycle stops nothing: %+v", r)
			}
			// The platform's row is the only word on which session is open: without it nothing is typed.
			e.notTyped(t, r, "could not be read")
			if e.took < 280*time.Millisecond {
				t.Errorf("an unknown lifecycle gets the long-lived end wait: %s", e.took)
			}
			if strings.Contains(r.reason, "did not end") {
				t.Errorf("the report claims nothing about a session it did not read: %q", r.reason)
			}
		})
	}
	e := newEnd3948(t, row3948("", desiredStopped, reasonNoOpenTask, "sess1"))
	if r := e.run(t); e.stops() != 0 || e.took < 280*time.Millisecond {
		t.Errorf("a row with no lifecycle is long-lived: %+v stops=%d took=%s", r, e.stops(), e.took)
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
	*fakeAgent
	handle string
	dead   atomic.Bool
}

// Alive is the direct liveness check on the pinned process (false: gone, or the check failed).
func (a *termAgent3948) Alive() bool { return !a.dead.Load() }

func (a *termAgent3948) Terminal() (string, int, string) { return a.handle, 7, "" }

func newTermAgent3948(handle string) *termAgent3948 {
	return &termAgent3948{fakeAgent: &fakeAgent{done: make(chan struct{}), pid: 7}, handle: handle}
}

// #3972 (AT0.14493.1.8 F3): the stop count follows a replaced agent, not only the one installed first.
func TestTheStopCountFollowsAReplacedAgent3972(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.install(newTermAgent3948("term_2"))
	if e.stops() != 0 {
		t.Fatalf("nothing stopped yet: %d", e.stops())
	}
	e.agent.Terminate()
	if e.stops() != 1 {
		t.Errorf("a stop of the replacement agent is counted: %d", e.stops())
	}
}

func TestPlatformEndTypesIntoTheLaunchedAgentsTerminalHandle3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.terms.terms = []orcaterm.Terminal{claudeTerm3948("term_a", irisTree3948), claudeTerm3948("term_b", irisTree3948)}
	e.install(newTermAgent3948("term_b"))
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

// ---- the fix head's pins (LOCAL F1 F2, BLIND 1-14) ----

var codexIdle3948 = []string{"  Worked for 33s • 16:32", "› Ask Codex to do anything", "  GPT-6-Sol high · ~/orca/workspaces/hadron-cli/iris · Start worker session as Iris", "  ? for shortcuts"}

func (e *end3948) notTyped(t *testing.T, r report, why string) {
	t.Helper()
	if got := e.terms.prompts(); len(got) != 0 {
		t.Fatalf("nothing may be typed (%s): %q", why, got)
	}
	if !strings.Contains(r.reason, "not typed") || !strings.Contains(r.reason, why) {
		t.Errorf("the report says the prompt was not typed and why (%q): %q", why, r.reason)
	}
}

// LOCAL F1, BLIND 2: a terminal is typed into only when the worktree's binding names this worker and this session.
func TestPlatformEndTypesOnlyWhereTheBindingNamesThisWorkerAndSession3948(t *testing.T) {
	for name, c := range map[string]struct {
		b   delivery.Binding
		why string
	}{
		"another worker":     {delivery.Binding{WorkerID: "id-other", SessionID: "sess1"}, "another worker"},
		"another session":    {delivery.Binding{WorkerID: "id-w-iris", SessionID: "sess2"}, "another session"},
		"no binding":         {delivery.Binding{}, "bound to no worker"},
		"unreadable":         {delivery.Binding{Unusable: true}, "cannot be read"},
		"worker, no session": {delivery.Binding{WorkerID: "id-w-iris"}, "another session"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
			e.fx.p.bound = func(string) delivery.Binding { return c.b }
			e.notTyped(t, e.run(t), c.why)
		})
	}
}

func TestPlatformEndChecksTheBindingAgainJustBeforeTheSend3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	calls := 0
	e.fx.p.bound = func(string) delivery.Binding {
		calls++
		if calls >= 2 { // the first read is at the choice; the one before the send finds a replacement
			return delivery.Binding{WorkerID: "id-w-iris", SessionID: "sess2"}
		}
		return delivery.Binding{WorkerID: "id-w-iris", SessionID: "sess1"}
	}
	e.notTyped(t, e.run(t), "another session")
}

func TestPlatformEndTypesOnlyIntoTheWorkersFamily3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	fam := "codex"
	e.terms.terms = []orcaterm.Terminal{{Handle: "term_1", WorktreePath: irisTree3948, AgentIdentity: &fam, Connected: true, Writable: true, IncarnationID: "inc-1"}}
	e.terms.tail = codexIdle3948
	e.notTyped(t, e.run(t), "codex")
}

func TestPlatformEndTypesOnlyIntoATerminalOfTheWorkersWorktree3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.terms.terms = []orcaterm.Terminal{claudeTerm3948("term_a", "/home/u/orca/workspaces/hadron-cli/otto")}
	e.install(newTermAgent3948("term_a"))
	e.notTyped(t, e.run(t), "not in the worker's worktree")
}

// BLIND 1: an end for a session that is over, or already replaced, prompts nobody.
func TestPlatformEndPromptsNoReplacementOrEndedSession3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess2"))
	e.notTyped(t, e.run(t), "another session")
	e = newEnd3948(t, shortNoTask3948(""))
	e.notTyped(t, e.run(t), "already ended")
	e = newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.fx.p.mu.Lock()
	e.fx.p.agentSessions["id-w-iris"] = "old-session"
	e.fx.p.mu.Unlock()
	e.notTyped(t, e.run(t), "launched agent serves")
	e = newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.op.Args = map[string]any{}
	e.notTyped(t, e.run(t), "names no session")
}

// LOCAL F2 (ruled): an untyped prompt's wait is the full wait even if the agent exits during it.
func TestAnUntypedPromptsWaitSurvivesTheAgentsExit3948(t *testing.T) {
	e := newEnd3948(t, shortNoTask3948("sess1"), shortNoTask3948("sess1"))
	e.terms.tail = claudeBusy3948
	c := *e.fx.p.config()
	ws := map[string]WorkerConfig{}
	for k, v := range c.Workers {
		ws[k] = v
	}
	w := ws["w-iris"]
	w.StopWait = "250ms"
	ws["w-iris"] = w
	c.Workers = ws
	e.fx.p.live.Store(&c)
	a := newTermAgent3948("term_1")
	e.install(a)
	// The agent exits as the host first reads its screen (a hook, not a sleep): before the wait starts, not in it.
	// The wait's select ignores the agent's done for an untyped prompt (done is nil), so the time of the exit does
	// not matter, and the untyped wait must still run in full.
	fired := false
	e.terms.onRead = func() { fired = true; close(a.done) }
	e.run(t)
	if !fired {
		t.Fatal("the end never read the terminal's screen, so the agent never exited: the test proves nothing")
	}
	if e.took < 240*time.Millisecond {
		t.Fatalf("the agent's exit ended an untyped prompt's wait after %s", e.took)
	}
	if e.src.count() != 2 {
		t.Errorf("one read before the wait and one after it: %d", e.src.count())
	}
}

func TestTheFreshReadComesAfterTheWait3948(t *testing.T) {
	e := newEnd3948(t, shortNoTask3948("sess1"), shortNoTask3948("sess1"))
	e.terms.tail = claudeBusy3948
	c := *e.fx.p.config()
	ws := map[string]WorkerConfig{}
	for k, v := range c.Workers {
		ws[k] = v
	}
	w := ws["w-iris"]
	w.StopWait = "250ms"
	ws["w-iris"] = w
	c.Workers = ws
	e.fx.p.live.Store(&c)
	// The wait starts after the host's last look at the terminal (nothing is typed into a busy one), so the
	// separation is measured from that look, not from the first read of the row; and the stop is the decision of
	// the fresh read: none has happened when it is read (#3972, the wait/stop boundary).
	var looked time.Time
	e.terms.onRead = func() { looked = time.Now() } // the first (and, for a busy terminal, the only) screen read
	stopsAtFreshRead := -1
	e.src.onRead = func(n int) {
		if n == 2 {
			stopsAtFreshRead = e.stops()
		}
	}
	e.run(t)
	if len(e.src.at) != 2 || looked.IsZero() {
		t.Fatalf("two reads of the row and a look at the terminal were expected: reads %v, looked %v", e.src.at, looked)
	}
	if gap := e.src.at[1].Sub(looked); gap < 240*time.Millisecond {
		t.Fatalf("the fresh read came %v after the terminal was looked at (reads %v)", gap, e.src.at)
	}
	if stopsAtFreshRead != 0 {
		t.Errorf("a process was stopped before the fresh read decided: %d", stopsAtFreshRead)
	}
	if e.stops() != 1 {
		t.Errorf("the fresh read (NO_OPEN_TASK) then stops it: %d", e.stops())
	}
}

// BLIND 3, 4, 7: the stop needs STOPPED, a session that is the one named, and a lifecycle the platform does not hold.
func TestPlatformEndStopNeedsADesiredStopAndANamedSession3948(t *testing.T) {
	e := newEnd3948(t, shortNoTask3948("sess1"), row3948(lifecycleShortLived, desiredRunning, reasonNoOpenTask, "sess1"))
	if r := e.run(t); e.stops() != 0 || !strings.Contains(r.reason, "left running") {
		t.Fatalf("SHORT_LIVED, RUNNING, NO_OPEN_TASK is contradictory and stops nothing: %+v stops=%d", r, e.stops())
	}
	e = newEnd3948(t, shortNoTask3948("sess1"), row3948(lifecycleShortLived, "", reasonNoOpenTask, "sess1"))
	if e.run(t); e.stops() != 0 {
		t.Fatalf("a null desired state stops nothing")
	}
	e = newEnd3948(t, shortNoTask3948("sess1"), shortNoTask3948("sess1"))
	e.op.Args = map[string]any{}
	if e.run(t); e.stops() != 0 {
		t.Fatalf("an end that names no session cannot be tied to the open one: nothing is stopped")
	}
}

func TestPlatformEndTreatsASweepOffWorkerLikeALeaveAloneOne3948(t *testing.T) {
	e := newEnd3948(t, row3948(lifecycleShortLived, "", string(gen.DesiredStateReasonSweepOff), "sess1"))
	r := e.run(t)
	if e.stops() != 0 || e.took < 280*time.Millisecond || !strings.Contains(r.reason, "SWEEP_OFF") {
		t.Fatalf("the platform holds it: no stop, the long wait, and the report says why: %+v stops=%d took=%s", r, e.stops(), e.took)
	}
}

// BLIND 5, 6: the report says what was seen of the session, and not more.
func TestPlatformEndReportsWhatItSawOfTheSession3948(t *testing.T) {
	e := newEnd3948(t, shortNoTask3948("sess1"), row3948(lifecycleShortLived, desiredRunning, reasonHoldsTask, "sess2"))
	if r := e.run(t); !strings.Contains(r.reason, "another open session") || strings.Contains(r.reason, "did not end within") {
		t.Errorf("a replacement session is reported as one, even when it holds a task: %q", r.reason)
	}
	e = newEnd3948(t, shortNoTask3948("sess1"), read3948{err: errors.New("server down")})
	if r := e.run(t); !strings.Contains(r.reason, "could not be verified") || strings.Contains(r.reason, "did not end within") {
		t.Errorf("an unread session is not reported as one that did not end: %q", r.reason)
	}
}

// BLIND 8, 12: the terminal paths that type nothing, each with its cause.
func TestPlatformEndTerminalFailuresTypeNothingAndSayWhy3948(t *testing.T) {
	long := row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1")
	e := newEnd3948(t, long)
	e.terms.listErr = errors.New("orca exploded")
	e.notTyped(t, e.run(t), "orca exploded")
	e = newEnd3948(t, long)
	e.terms.noShot = true
	e.notTyped(t, e.run(t), "locked")
	e = newEnd3948(t, long)
	e.fx.p.mu.Lock()
	delete(e.fx.p.agents, "id-w-iris")
	e.fx.p.mu.Unlock()
	e.notTyped(t, e.run(t), "no agent this host launched")
	e = newEnd3948(t, long)
	e.install(newTermAgent3948("term_gone"))
	e.notTyped(t, e.run(t), "not in Orca's list")
	e = newEnd3948(t, long)
	e.fx.p.endTerm = nil
	e.notTyped(t, e.run(t), "no Orca terminal client")
}

// #3972 (AT0.14493.1.2 F8, F12): the cause of a terminal-list failure, and of a failed lifecycle read, is one
// line and bounded in the report, not the raw error; and a handle Orca lists twice is judged by its first row.
// causeRunes3972 is relaunchCause's bound (512 characters) plus its one-rune ellipsis.
const causeRunes3972 = 512 + 1

func TestPlatformEndReportsTheCauseOfAFailedListAsOneBoundedLine3972(t *testing.T) {
	raw := errors.New("orca\nexploded\t" + strings.Repeat("x", 700))
	long := row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1")
	e := newEnd3948(t, long)
	e.terms.listErr = raw
	r := e.run(t)
	e.notTyped(t, r, "terminal list is unavailable (orca exploded")
	cause := func(reason, opener string) string {
		i := strings.Index(reason, opener)
		if i < 0 {
			return ""
		}
		rest := reason[i+len(opener):]
		if j := strings.Index(rest, ")"); j >= 0 {
			return rest[:j]
		}
		return rest
	}
	// 512 characters of the raw cause, then the ellipsis.
	if c := cause(r.reason, "terminal list is unavailable ("); strings.ContainsAny(c, "\n\t") || len([]rune(c)) != causeRunes3972 || !strings.HasSuffix(c, "…") {
		t.Errorf("the cause is one line, cut at 512 characters and marked: %d runes %q", len([]rune(c)), c)
	}
	e = newEnd3948(t, read3948{err: raw})
	r = e.run(t)
	if c := cause(r.reason, "its lifecycle could not be read ("); !strings.HasPrefix(c, "orca exploded") || strings.ContainsAny(c, "\n\t") || len([]rune(c)) != causeRunes3972 || !strings.HasSuffix(c, "…") {
		t.Errorf("the lifecycle read's cause is one bounded line too: %d runes %q", len([]rune(c)), c)
	}
}

func TestPlatformEndJudgesAListedHandleByItsFirstRow3972(t *testing.T) {
	other := "/home/u/orca/workspaces/hadron-cli/otto"
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.terms.terms = []orcaterm.Terminal{claudeTerm3948("term_1", other), claudeTerm3948("term_1", irisTree3948)}
	e.notTyped(t, e.run(t), "not in the worker's worktree")
	// The reverse order types: the first row decides; a duplicate is not itself a refusal (the test does not claim Orca never lists a handle twice).
	e = newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.terms.terms = []orcaterm.Terminal{claudeTerm3948("term_1", irisTree3948), claudeTerm3948("term_1", other)}
	e.run(t)
	if got := e.terms.prompts(); len(got) != 1 {
		t.Errorf("the first row is the worker's own: the prompt is typed once, got %q", got)
	}
}

// LOCAL delta F1, BLIND delta 1, 2: a binding and a family do not identify the process behind a terminal.
func TestPlatformEndTypesNothingWithoutALaunchedAgentForThisSession3948(t *testing.T) {
	long := row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1")
	// an unrelated same-family agent is the only terminal, the binding still names Iris and her session
	e := newEnd3948(t, long)
	e.fx.p.mu.Lock()
	delete(e.fx.p.agents, "id-w-iris")
	e.fx.p.mu.Unlock()
	e.terms.terms = []orcaterm.Terminal{claudeTerm3948("term_stranger", irisTree3948)}
	e.notTyped(t, e.run(t), "no agent this host launched")
	// a launched agent whose session is not recorded
	e = newEnd3948(t, long)
	e.fx.p.mu.Lock()
	delete(e.fx.p.agentSessions, "id-w-iris")
	e.fx.p.mu.Unlock()
	e.notTyped(t, e.run(t), "not recorded")
}

func TestPlatformEndTypesNothingWhenTheProcessBehindTheTerminalChanged3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.terms.incarnations = []string{"inc-1", "inc-2"}
	e.notTyped(t, e.run(t), "changed while it was being checked")
}

func TestPlatformEndReportsNoSessionOutcomeItDidNotRead3948(t *testing.T) {
	// an agent that exits early and a failed fresh read: the exit is reported, not "without its session ending"
	e := newEnd3948(t, shortNoTask3948("sess1"), read3948{err: errors.New("server down")})
	// The agent exits the moment the prompt is accepted (a hook on the send, not a sleep), so the exit is always
	// after a typed prompt and during the wait.
	var once sync.Once
	e.terms.onSend = func() { once.Do(func() { close(e.agent.done) }) }
	r := e.run(t)
	if !strings.Contains(r.reason, "could not be verified") || !strings.Contains(r.reason, "agent process exited") || strings.Contains(r.reason, "without its session ending") {
		t.Errorf("%q", r.reason)
	}
	// a long-lived worker that was never re-read: no claim that its session did not end
	e = newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	if r := e.run(t); strings.Contains(r.reason, "did not end") || !strings.Contains(r.reason, "did not read whether") {
		t.Errorf("%q", r.reason)
	}
}

func TestPlatformEndTypesNothingWhenOrcaReportsNoIncarnation3948(t *testing.T) {
	// two absent ids compare equal, so absence is refused outright (#3964 LOCAL F1)
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.terms.incarnations = []string{"", ""}
	e.notTyped(t, e.run(t), "no process incarnation")
}

func TestPlatformEndTypesNothingWhenTheSecondListingChangedTheTerminal3948(t *testing.T) {
	// same incarnation, but the second listing shows another family or a read-only terminal (#3964 BLIND P2)
	for name, mutate := range map[string]func(*orcaterm.Terminal){
		"family":   func(tm *orcaterm.Terminal) { f := "codex"; tm.AgentIdentity = &f },
		"writable": func(tm *orcaterm.Terminal) { tm.Writable = false },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
			e.terms.afterFirst = mutate
			e.notTyped(t, e.run(t), "changed while it was being checked")
		})
	}
}

func TestPlatformEndTypesNothingIntoAProcessThatIsNotTheOneLaunched3948(t *testing.T) {
	// the handle names another process from the first list on (#3964 LOCAL F1): the id differs from the launch's
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.terms.incarnations = []string{"inc-other", "inc-other"}
	e.notTyped(t, e.run(t), "not the one the agent was launched as")
}

func TestPlatformEndTypesNothingWhenTheLaunchProcessWasNeverIdentified3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.fx.p.mu.Lock()
	delete(e.fx.p.agentIncarnations, "id-w-iris")
	e.fx.p.mu.Unlock()
	e.notTyped(t, e.run(t), "not identified when the agent was launched")
}

func TestTrackingALaunchRecordsTheTerminalsIncarnation3948(t *testing.T) {
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.fx.p.mu.Lock()
	delete(e.fx.p.agentIncarnations, "id-w-iris")
	e.fx.p.mu.Unlock()
	e.terms.incarnations = []string{"inc-7"}
	e.fx.p.trackAgent("id-w-iris", "tree", e.agent)
	e.fx.p.mu.Lock()
	got := e.fx.p.agentIncarnations["id-w-iris"]
	e.fx.p.mu.Unlock()
	if got != "inc-7" {
		t.Errorf("recorded %q", got)
	}
}

func TestTrackingRecordsNoIncarnationWhenThePinnedProcessIsGone3948(t *testing.T) {
	// the process is gone after the row was read, or the liveness check failed: nothing is recorded (Peter, F1)
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.fx.p.mu.Lock()
	delete(e.fx.p.agentIncarnations, "id-w-iris")
	e.fx.p.mu.Unlock()
	e.terms.incarnations = []string{"inc-7"}
	e.agent.dead.Store(true)
	e.fx.p.trackAgent("id-w-iris", "tree", e.agent)
	e.fx.p.mu.Lock()
	got := e.fx.p.agentIncarnations["id-w-iris"]
	e.fx.p.mu.Unlock()
	if got != "" {
		t.Errorf("recorded %q for a gone process", got)
	}
}

func TestTrackingRecordsNothingForALaunchThatIsNoLongerTheTrackedOne3948(t *testing.T) {
	// the lookup returns after a newer launch was tracked: its incarnation is not the newer agent's
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.fx.p.mu.Lock()
	delete(e.fx.p.agentIncarnations, "id-w-iris")
	e.fx.p.mu.Unlock()
	e.terms.incarnations = []string{"inc-7"}
	newer := newTermAgent3948("term_b")
	e.terms.onList = func(int) {
		e.fx.p.mu.Lock()
		e.fx.p.agents["id-w-iris"] = newer
		e.fx.p.mu.Unlock()
	}
	e.fx.p.trackAgent("id-w-iris", "tree", e.agent)
	e.fx.p.mu.Lock()
	got := e.fx.p.agentIncarnations["id-w-iris"]
	e.fx.p.mu.Unlock()
	if got != "" {
		t.Errorf("recorded %q for a superseded launch", got)
	}
}

func TestPlatformEndTypesNothingWhenTheAgentIsGoneBeforeTheSend3948(t *testing.T) {
	// the terminal outlives its agent: an unchanged incarnation alone does not show the agent still runs there
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.terms.onList = func(n int) {
		if n >= 1 {
			e.agent.dead.Store(true)
		}
	}
	e.notTyped(t, e.run(t), "no longer running")
}

func TestTrackingRecordsNothingWhenTheProcessDiesDuringTheList3948(t *testing.T) {
	// liveness is checked after the row is read, not before: a death during the list records nothing (LOCAL P2)
	e := newEnd3948(t, row3948("LONG_LIVED", desiredRunning, reasonLongLived, "sess1"))
	e.fx.p.mu.Lock()
	delete(e.fx.p.agentIncarnations, "id-w-iris")
	e.fx.p.mu.Unlock()
	e.terms.incarnations = []string{"inc-7"}
	lists := 0
	e.terms.onList = func(int) { lists++; e.agent.dead.Store(true) }
	e.fx.p.trackAgent("id-w-iris", "tree", e.agent)
	if lists == 0 {
		t.Fatal("the terminal list never ran")
	}
	e.fx.p.mu.Lock()
	got := e.fx.p.agentIncarnations["id-w-iris"]
	e.fx.p.mu.Unlock()
	if got != "" {
		t.Errorf("recorded %q though the process died during the list", got)
	}
}
