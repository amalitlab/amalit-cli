package hostmove

import (
	"context"
	"errors"
	"strings"
	"testing"
)

var move = Move{AppID: "app1", WorkerID: "w1", From: "orca1", To: "m1"}

type world struct {
	log      []string
	agents   int
	session  Session
	binding  Binding
	inside   bool
	running  bool
	idleErr  error
	stopErr  error
	stops    bool // Stop removes the agent
	assigned map[string]bool
	bound    *Binding
	fail     string    // step that errs
	reports  []*Report // successive reads; the last repeats
	reads    int
	waits    int
	// busyAt, when set, is the idle read that finds the agent busy.
	busyAt int
	idles  int
	held   bool // the target lock
	// hadTarget: the target had the worker before the source run.
	hadTarget bool
	// unheld: the worker's mark is gone. proven: this machine accepted the
	// source's report before. onRelease runs once the hold is off.
	unheld, proven bool
	onRelease      func()
	// releaseErr is the state of the context the hold was released under.
	releaseErr error
}

func report(host, status, reason, checked, stored string) *Report {
	return &Report{Host: host, Status: status, Reason: reason, CheckedAt: checked, ReportedAt: stored}
}

// quiet is the normal case: the target's own report is stored, then a new one
// from the source says no agent.
func quiet() []*Report {
	return []*Report{
		report("m1", "dark", "no_terminal", "2026-12-14T10:00:30Z", "2026-12-14T10:00:31Z"),
		report("orca1", "dark", "bare_shell", "2026-12-14T10:01:00Z", "2026-12-14T10:01:01Z"),
	}
}

func newWorld() *world {
	return &world{agents: 1, stops: true, session: Session{WorkerID: "w1", Live: true},
		reports: quiet(), binding: Binding{Dir: "/src/wt", WorkerID: "w1", SessionID: "s1"}, assigned: map[string]bool{"orca1": true, "m1": true}}
}

func (w *world) step(name string) error {
	w.log = append(w.log, name)
	if w.fail == name {
		return errors.New(name + " failed")
	}
	return nil
}

func (w *world) source() SourceDeps {
	return SourceDeps{
		Binding:        func(context.Context) (Binding, error) { return w.binding, nil },
		Session:        func(context.Context, string) (Session, error) { return w.session, nil },
		CallerInside:   func(context.Context, string) (bool, error) { return w.inside, nil },
		Preflight:      func(context.Context) error { return w.step("preflight") },
		Confirm:        func(context.Context) error { return w.step("confirm") },
		CreateWorktree: func(context.Context) error { return w.step("worktree") },
		Hold: func(context.Context, string) (func(context.Context) error, error) {
			return func(ctx context.Context) error {
				w.releaseErr = ctx.Err()
				return w.step("release")
			}, w.step("hold")
		},
		UnassignTarget:    func(context.Context) error { return w.step("unassign-target") },
		TargetWasAssigned: func() bool { return w.hadTarget },
		Assign:            func(context.Context) error { return w.step("assign") },
		SourceStillRuns: func(context.Context) (bool, error) {
			return w.running, w.step("desired")
		},
		WaitIdle: func(context.Context, string) error {
			w.log = append(w.log, "idle")
			if w.idles++; w.idles == w.busyAt {
				return errors.New("busy")
			}
			return w.idleErr
		},
		Stop: func(context.Context, string) error {
			w.log = append(w.log, "stop")
			if w.stops {
				w.agents = 0
			}
			return w.stopErr
		},
		Census: func(context.Context, string) (int, error) { return w.agents, w.step("census") },
		Now:    func() string { return "2026-12-14T10:00:00Z" },
	}
}

func (w *world) target() TargetDeps {
	return TargetDeps{
		Here: func(context.Context) error {
			if w.fail == "here" {
				return errors.New("here failed")
			}
			return nil
		},
		Lock: func(context.Context) (func(), error) {
			if w.fail == "lock" {
				return nil, errors.New("lock failed")
			}
			w.held = true
			return func() { w.held = false }, nil
		},
		Prepare: func(context.Context, string) error {
			if w.fail == "prepare" {
				return errors.New("prepare failed")
			}
			return nil
		},
		Session:          func(context.Context, string) (Session, error) { return w.session, nil },
		Assigned:         func(_ context.Context, h string) (bool, error) { return w.assigned[h], nil },
		Worktree:         func(context.Context) (string, *Binding, error) { return "/dst/wt", w.bound, nil },
		Census:           func(context.Context, string) (int, error) { return w.agents, w.step("census") },
		Confirm:          func(context.Context) error { return w.step("confirm") },
		ResumeClaim:      func(context.Context, string) error { return w.step("claim") },
		Launch:           func(context.Context, string) error { return w.step("launch") },
		AwaitBinding:     func(context.Context, string, string) error { return w.step("await") },
		OldReceiptAdvice: func() string { return ": start over" },
		Held:             func(context.Context) (bool, error) { return !w.unheld, nil },
		SaveProof: func(context.Context, Receipt) error {
			if err := w.step("save"); err != nil {
				return err
			}
			w.proven = true
			return nil
		},
		Proven:      func(context.Context, Receipt) (bool, error) { return w.proven, nil },
		ForgetProof: func() { w.log = append(w.log, "forget"); w.proven = false },
		Unassign: func(context.Context) error {
			if err := w.step("unassign"); err != nil {
				return err
			}
			w.assigned["orca1"] = false
			return nil
		},
		Release: func(context.Context, string) error {
			if err := w.step("release"); err != nil {
				return err
			}
			if w.onRelease != nil {
				w.onRelease()
			}
			return nil
		},
		Unbind: func(context.Context, string, string) error { w.bound = nil; return w.step("unbind") },
		Report: func(context.Context) (*Report, error) {
			if len(w.reports) == 0 {
				return nil, nil
			}
			r := w.reports[min(w.reads, len(w.reports)-1)]
			w.reads++
			return r, nil
		},
		Wait: func(context.Context) error {
			if w.waits++; w.waits > 10 {
				return context.DeadlineExceeded
			}
			return nil
		},
	}
}

func joined(w *world) string { return strings.Join(w.log, " ") }

func TestSourceRunsInOrderAndIssuesAReceipt(t *testing.T) {
	w := newWorld()
	r, err := Source(context.Background(), move, w.source())
	if err != nil {
		t.Fatal(err)
	}
	if want := "preflight confirm idle worktree hold assign desired idle stop census"; joined(w) != want {
		t.Fatalf("order = %q, want %q", joined(w), want)
	}
	want := Receipt{Version: ReceiptVersionHeld, SourceAssigned: true, AppID: "app1", WorkerID: "w1", SessionID: "s1", From: "orca1", To: "m1", StoppedAt: "2026-12-14T10:00:00Z"}
	if r != want {
		t.Fatalf("receipt = %+v", r)
	}
}

// Every refusal here must come before the first write.
func TestSourceRefusesBeforeAnyWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*world)
		says string
	}{
		"another worker's worktree": {func(w *world) { w.binding.WorkerID = "w2" }, "not bound to this worker"},
		"no session in the binding": {func(w *world) { w.binding.SessionID = "" }, "not bound to this worker"},
		"ended session":             {func(w *world) { w.session.Ended = true }, "has ended"},
		"session of another worker": {func(w *world) { w.session.WorkerID = "w2" }, "another worker"},
		"run by the worker itself":  {func(w *world) { w.inside = true }, "inside the agent"},
		"preflight":                 {func(w *world) { w.fail = "preflight" }, "preflight failed"},
	} {
		w := newWorld()
		tc.edit(w)
		r, err := Source(context.Background(), move, w.source())
		if err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Fatalf("%s: err = %v, want %q", name, err, tc.says)
		}
		if r != (Receipt{}) {
			t.Errorf("%s: a refusal issued a receipt", name)
		}
		for _, s := range w.log {
			if s != "preflight" {
				t.Errorf("%s: %q ran before the refusal", name, s)
			}
		}
	}
}

// No receipt unless the agent is observed gone, so step 4 has nothing to run on.
func TestSourceIssuesNoReceiptWhileTheAgentRuns(t *testing.T) {
	for name, edit := range map[string]func(*world){
		"stop left an agent":                   func(w *world) { w.stops = false },
		"census unreadable":                    func(w *world) { w.fail = "census" },
		"stop errs":                            func(w *world) { w.stopErr = errors.New("no"); w.stops = false },
		"never idle":                           func(w *world) { w.idleErr = errors.New("busy") },
		"platform still runs it on the source": func(w *world) { w.running = true },
		"assign fails":                         func(w *world) { w.fail = "assign" },
		"busy by the stop":                     func(w *world) { w.busyAt = 2 },
		"worktree fails":                       func(w *world) { w.fail = "worktree" },
	} {
		w := newWorld()
		edit(w)
		r, err := Source(context.Background(), move, w.source())
		if err == nil || r != (Receipt{}) {
			t.Fatalf("%s: receipt %+v, err %v", name, r, err)
		}
	}
}

// hadron-cli#3826: the hold lasts from before the assign. A run that stopped
// nothing undoes its own assignment and then the hold; once the stop was tried
// both stay, for the target run or a repeat.
func TestSourceHoldOutlivesAFailedRun3826(t *testing.T) {
	const before = "preflight confirm idle worktree hold"
	const undone = " unassign-target release"
	for name, tc := range map[string]struct {
		edit func(*world)
		want string
	}{
		"hold fails":            {func(w *world) { w.fail = "hold" }, before},
		"assign fails":          {func(w *world) { w.fail = "assign" }, before + " assign" + undone},
		"assign, target had it": {func(w *world) { w.fail, w.hadTarget = "assign", true }, before + " assign"},
		"undo fails":            {func(w *world) { w.running, w.fail = true, "unassign-target" }, before + " assign desired unassign-target"},
		"busy by the stop":      {func(w *world) { w.busyAt = 2 }, before + " assign desired idle" + undone},
		"busy, target had it":   {func(w *world) { w.busyAt, w.hadTarget = 2, true }, before + " assign desired idle"},
		"stop left an agent":    {func(w *world) { w.stops = false }, before + " assign desired idle stop census"},
	} {
		w := newWorld()
		tc.edit(w)
		if _, err := Source(context.Background(), move, w.source()); err == nil || joined(w) != tc.want {
			t.Errorf("%s: order %q, want %q (err %v)", name, joined(w), tc.want, err)
		}
	}
}

// An interrupted run that stopped nothing is still undone.
func TestSourceUndoesAfterTheRunIsInterrupted3826(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w := newWorld()
	d := w.source()
	d.SourceStillRuns = func(ctx context.Context) (bool, error) {
		cancel()
		return false, ctx.Err()
	}
	if _, err := Source(ctx, move, d); err == nil || !strings.HasSuffix(joined(w), "unassign-target release") || w.releaseErr != nil {
		t.Fatalf("err %v, order %q, release context %v", err, joined(w), w.releaseErr)
	}
}

func TestSourceNeverStopsABusyAgentOrOneTheHoldDoesNotStop(t *testing.T) {
	for _, edit := range []func(*world){
		func(w *world) { w.idleErr = errors.New("busy") },
		func(w *world) { w.running = true },
		func(w *world) { w.fail = "worktree" },
		func(w *world) { w.busyAt = 2 },
		func(w *world) { w.fail = "assign" },
	} {
		w := newWorld()
		edit(w)
		_, _ = Source(context.Background(), move, w.source())
		if strings.Contains(joined(w), "stop") {
			t.Fatalf("stopped: %q", joined(w))
		}
	}
}

func receipt() Receipt {
	return Receipt{Version: ReceiptVersionHeld, SourceAssigned: true, AppID: "app1", WorkerID: "w1", SessionID: "s1", From: "orca1", To: "m1", StoppedAt: "2026-12-14T10:00:00Z"}
}

func TestTargetLaunchesAndAwaitsTheSameSession(t *testing.T) {
	w := newWorld()
	w.agents = 0
	res, err := Target(context.Background(), move, receipt(), w.target())
	if err != nil {
		t.Fatal(err)
	}
	if joined(w) != "census confirm census save unassign release census launch await forget" || res != (Result{SessionID: "s1", Dir: "/dst/wt", Launched: true}) {
		t.Fatalf("%q %+v", joined(w), res)
	}
}

func TestTargetClaimsOnlyForASessionNoLongerLive(t *testing.T) {
	w := newWorld()
	w.agents, w.session.Live = 0, false
	if _, err := Target(context.Background(), move, receipt(), w.target()); err != nil {
		t.Fatal(err)
	}
	if joined(w) != "census confirm census save unassign release claim census launch await forget" {
		t.Fatalf("%q", joined(w))
	}
}

// The agent already runs here: the hold is taken off and nothing is launched.
func TestTargetAlreadyResumedIsANoOp(t *testing.T) {
	w := newWorld()
	w.assigned["orca1"] = false
	w.bound = &Binding{Dir: "/dst/wt", WorkerID: "w1", SessionID: "s1"}
	res, err := Target(context.Background(), move, receipt(), w.target())
	if err != nil || res.Launched || joined(w) != "census release forget" {
		t.Fatalf("%+v %v %q", res, err, joined(w))
	}
}

// Once the hold is off this host may relaunch the worker before this run does:
// the run then finishes without a second agent, or refuses one that has not
// bound the session (hadron-cli#3903).
func TestTargetLaunchesNoSecondAgentAfterTheRelease3903(t *testing.T) {
	for name, bound := range map[string]bool{"it bound the session": true, "it has not bound": false} {
		w := newWorld()
		w.agents = 0
		w.onRelease = func() {
			w.agents = 1
			if bound {
				w.bound = &Binding{Dir: "/dst/wt", WorkerID: "w1", SessionID: "s1"}
			}
		}
		res, err := Target(context.Background(), move, receipt(), w.target())
		if strings.Contains(joined(w), "launch") || res.Launched || bound != (err == nil) || bound != (res.SessionID == "s1") {
			t.Errorf("%s: %+v %v %q", name, res, err, joined(w))
		}
	}
}

// A run that ended after the unassign is repeated on the report it accepted
// then: the source can send no other, so none is waited for (hadron-cli#3903).
func TestTargetRepeatsAfterTheUnassignWithoutAReport3903(t *testing.T) {
	for _, step := range []string{"release", "launch"} {
		w := newWorld()
		w.agents, w.fail = 0, step
		if _, err := Target(context.Background(), move, receipt(), w.target()); err == nil || w.assigned["orca1"] {
			t.Fatalf("%s: err %v, assigned %v", step, err, w.assigned)
		}
		w.fail, w.log, w.reads, w.waits, w.reports = "", nil, 0, 0, nil
		res, err := Target(context.Background(), move, receipt(), w.target())
		if err != nil || !res.Launched || w.reads != 0 || w.waits != 0 {
			t.Errorf("%s: repeat %+v %v, %d reads, %d waits", step, res, err, w.reads, w.waits)
		}
	}
	w := newWorld()
	w.agents, w.assigned["orca1"] = 0, false
	if _, err := Target(context.Background(), move, receipt(), w.target()); err == nil || !strings.Contains(err.Error(), "never accepted") || w.waits != 0 {
		t.Errorf("no report was ever accepted here: %v", err)
	}
}

// A receipt of the order before hadron-cli#3903 is refused at once: its source
// is unassigned and can report no more. One whose agent already resumed is done.
func TestTargetDoesNotWaitOnAnOldReceipt3903(t *testing.T) {
	old := receipt()
	old.Version, old.SourceAssigned = ReceiptVersion, false
	w := newWorld()
	w.agents, w.assigned["orca1"] = 0, false
	_, err := Target(context.Background(), move, old, w.target())
	if err == nil || !strings.Contains(err.Error(), "older release") || !strings.Contains(err.Error(), "start over") || w.waits != 0 || joined(w) != "" {
		t.Fatalf("err %v, %d waits, did %q", err, w.waits, joined(w))
	}
	w = newWorld()
	w.assigned["orca1"] = false
	w.bound = &Binding{Dir: "/dst/wt", WorkerID: "w1", SessionID: "s1"}
	if res, err := Target(context.Background(), move, old, w.target()); err != nil || res.Launched || joined(w) != "census" {
		t.Fatalf("already resumed: %+v %v %q", res, err, joined(w))
	}
}

func TestTargetRefusesToLaunch(t *testing.T) {
	for name, tc := range map[string]struct {
		edit    func(*world)
		receipt func(*Receipt)
		says    string
	}{
		"no receipt":                 {receipt: func(r *Receipt) { *r = Receipt{} }, says: "receipt"},
		"receipt of another version": {receipt: func(r *Receipt) { r.Version = 1 }, says: "receipt"},
		"other worker":               {receipt: func(r *Receipt) { r.WorkerID = "w2" }, says: "receipt"},
		"other source":               {receipt: func(r *Receipt) { r.From = "x" }, says: "receipt"},
		"other target":               {receipt: func(r *Receipt) { r.To = "x" }, says: "receipt"},
		"other app":                  {receipt: func(r *Receipt) { r.AppID = "x" }, says: "receipt"},
		"no stop time":               {receipt: func(r *Receipt) { r.StoppedAt = "" }, says: "receipt"},
		"ended session":              {edit: func(w *world) { w.session.Ended = true }, says: "has ended"},
		"session of another":         {edit: func(w *world) { w.session.WorkerID = "w2" }, says: "another worker"},
		"old receipt, put back":      {receipt: func(r *Receipt) { r.Version, r.SourceAssigned = 1, false }, says: "still assigned"},
		"the hold is gone":           {edit: func(w *world) { w.unheld = true }, says: "no longer marked"},
		"not assigned here":          {edit: func(w *world) { w.assigned = map[string]bool{} }, says: "not assigned"},
		"worktree bound elsewise":    {edit: func(w *world) { w.bound = &Binding{WorkerID: "w2", SessionID: "s9"} }, says: "bound to"},
		"an agent already there":     {edit: func(w *world) { w.agents = 1 }, says: "already runs"},
		"census unreadable":          {edit: func(w *world) { w.fail = "census" }, says: "census failed"},
		"not the target machine":     {edit: func(w *world) { w.fail = "here" }, says: "here failed"},
		"another run holds the tree": {edit: func(w *world) { w.fail = "lock" }, says: "lock failed"},
		"the launch cannot be built": {edit: func(w *world) { w.fail, w.session.Live = "prepare", false }, says: "prepare failed"},
		"bound and no agent":         {edit: func(w *world) { w.assigned["orca1"] = false; w.bound = &Binding{WorkerID: "w1", SessionID: "s1"} }, says: "no agent runs"},
	} {
		w := newWorld()
		w.agents = 0
		if tc.edit != nil {
			tc.edit(w)
		}
		r := receipt()
		if tc.receipt != nil {
			tc.receipt(&r)
		}
		_, err := Target(context.Background(), move, r, w.target())
		if err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Fatalf("%s: err = %v, want %q", name, err, tc.says)
		}
		if strings.Contains(joined(w), "launch") || strings.Contains(joined(w), "claim") {
			t.Fatalf("%s: %q", name, joined(w))
		}
	}
}

// Acceptance 3 across two machines (Xabat on cli#3784): the receipt alone is
// not enough, because the agent can come back after it is printed.
func TestTargetResumesOnlyOnAFreshNoAgentReportFromTheSource(t *testing.T) {
	stale := report("orca1", "dark", "bare_shell", "2026-12-14T10:01:00Z", "2026-12-14T10:01:01Z")
	own := report("m1", "dark", "no_terminal", "2026-12-14T10:00:30Z", "2026-12-14T10:00:31Z")
	for name, tc := range map[string]struct {
		reports []*Report
		says    string // "" goes on
	}{
		"fresh no-agent report":          {reports: quiet()},
		"first report ever":              {reports: []*Report{nil, stale}},
		"the agent came back":            {reports: []*Report{own, report("orca1", "idle", "", "2026-12-14T10:01:00Z", "2026-12-14T10:01:01Z")}, says: "runs on the source"},
		"came back after a quiet report": {reports: []*Report{stale, report("orca1", "busy", "", "2026-12-14T10:02:00Z", "2026-12-14T10:02:01Z")}, says: "runs on the source"},
		"locked is an agent":             {reports: []*Report{own, report("orca1", "locked", "rate_limited", "2026-12-14T10:01:00Z", "2026-12-14T10:01:01Z")}, says: "runs on the source"},
		"no report at all":               {reports: nil, says: "no report"},
		"only the report already stored": {reports: []*Report{stale}, says: "no report"},
		"only the target reports":        {reports: []*Report{own, report("m1", "dark", "no_terminal", "2026-12-14T10:05:00Z", "2026-12-14T10:05:01Z")}, says: "no report"},
		"checked before the stop":        {reports: []*Report{own, report("orca1", "dark", "bare_shell", "2026-12-14T09:59:59Z", "2026-12-14T10:01:01Z")}, says: "no report"},
		"dark for another reason":        {reports: []*Report{own, report("orca1", "dark", "unrecognized", "2026-12-14T10:01:00Z", "2026-12-14T10:01:01Z")}, says: "no report"},
	} {
		w := newWorld()
		w.agents, w.session.Live, w.reports = 0, false, tc.reports
		_, err := Target(context.Background(), move, receipt(), w.target())
		if tc.says == "" {
			if err != nil || !strings.Contains(joined(w), "launch") {
				t.Fatalf("%s: %v %q", name, err, joined(w))
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Fatalf("%s: err = %v, want %q", name, err, tc.says)
		}
		if strings.Contains(joined(w), "launch") || strings.Contains(joined(w), "claim") {
			t.Fatalf("%s: %q", name, joined(w))
		}
	}
}

// The person is asked only after every check that can refuse, and a "no"
// writes, stops and launches nothing.
func TestTheMoveAsksAfterItsChecksAndBeforeItActs(t *testing.T) {
	w := newWorld()
	w.fail = "preflight"
	if _, err := Source(context.Background(), move, w.source()); err == nil || strings.Contains(joined(w), "confirm") {
		t.Fatalf("asked about a move already refused: %q %v", joined(w), err)
	}
	w = newWorld()
	w.fail = "confirm"
	if _, err := Source(context.Background(), move, w.source()); err == nil || joined(w) != "preflight confirm" {
		t.Fatalf("source after no: %q %v", joined(w), err)
	}
	r := receipt()
	w = newWorld()
	w.agents, w.fail, w.session.Live = 0, "confirm", false
	if _, err := Target(context.Background(), move, r, w.target()); err == nil || joined(w) != "census confirm" {
		t.Fatalf("target after no: %q %v", joined(w), err)
	}
	// A launch that never binds still says it launched.
	w = newWorld()
	w.agents, w.fail = 0, "await"
	res, err := Target(context.Background(), move, r, w.target())
	if err == nil || !res.Launched || res.SessionID != "s1" || res.Dir != "/dst/wt" {
		t.Fatalf("%+v %v", res, err)
	}
}

// The lock covers the launch and the wait for its binding, and is let go.
func TestTargetHoldsItsLockUntilTheAgentHasBound(t *testing.T) {
	w := newWorld()
	w.agents = 0
	d := w.target()
	d.AwaitBinding = func(context.Context, string, string) error {
		if !w.held {
			t.Error("the lock was let go before the binding")
		}
		return nil
	}
	if _, err := Target(context.Background(), move, receipt(), d); err != nil || w.held {
		t.Fatalf("err %v held %v", err, w.held)
	}
}

// The wait for the source's report can take minutes, so the worktree is read
// again just before the launch.
func TestTargetRechecksItsWorktreeAfterTheSourceReport(t *testing.T) {
	for name, appear := range map[string]func(*world){
		"an agent appeared":  func(w *world) { w.agents = 1 },
		"a binding appeared": func(w *world) { w.bound = &Binding{WorkerID: "w2", SessionID: "s9"} },
	} {
		w := newWorld()
		w.agents, w.session.Live = 0, false
		d := w.target()
		read := d.Report
		d.Report = func(ctx context.Context) (*Report, error) {
			appear(w)
			return read(ctx)
		}
		_, err := Target(context.Background(), move, receipt(), d)
		if err == nil || strings.Contains(joined(w), "launch") || strings.Contains(joined(w), "claim") {
			t.Fatalf("%s: err %v, did %q", name, err, joined(w))
		}
	}
}

// hadron-cli#3903: a target that registers only what it is assigned, from its
// next check-in, is waited for after the assign and before anything leaves the
// source; a wait that fails is undone like a failed assign.
func TestSourceWaitsForTheTargetToTakeTheWorkerUp3903(t *testing.T) {
	const before = "preflight confirm idle worktree hold assign placed"
	for name, tc := range map[string]struct {
		fail string
		had  bool
		want string
	}{
		"taken up":                      {want: before + " desired idle stop census"},
		"never taken up":                {fail: "placed", want: before + " unassign-target release"},
		"never taken up, target had it": {fail: "placed", had: true, want: before},
	} {
		w := newWorld()
		w.fail, w.hadTarget = tc.fail, tc.had
		d := w.source()
		d.Placed = func(context.Context) error { return w.step("placed") }
		_, err := Source(context.Background(), move, d)
		if (err != nil) != (tc.fail != "") || joined(w) != tc.want {
			t.Errorf("%s: order %q, want %q (err %v)", name, joined(w), tc.want, err)
		}
	}
}
