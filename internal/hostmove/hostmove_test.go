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
		reports: quiet(), binding: Binding{Dir: "/src/wt", WorkerID: "w1", SessionID: "s1"}, assigned: map[string]bool{"m1": true}}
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
		ReleaseFailed:     func(error) { w.log = append(w.log, "release-failed") },
		Unassign:          func(context.Context) error { return w.step("unassign") },
		Assign:            func(context.Context) error { return w.step("assign") },
		SourceStillRuns: func(context.Context) (bool, error) {
			return w.running, w.step("desired")
		},
		SourceReports: func(context.Context) error { return w.step("reports") },
		WaitIdle: func(context.Context, string) error {
			w.log = append(w.log, "idle")
			if w.idles++; w.idles == w.busyAt {
				return errors.New("busy")
			}
			return w.idleErr
		},
		Rerun: func() string { return "run it again with more" },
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
		Session:      func(context.Context, string) (Session, error) { return w.session, nil },
		Assigned:     func(_ context.Context, h string) (bool, error) { return w.assigned[h], nil },
		Worktree:     func(context.Context) (string, *Binding, error) { return "/dst/wt", w.bound, nil },
		Census:       func(context.Context, string) (int, error) { return w.agents, w.step("census") },
		Confirm:      func(context.Context) error { return w.step("confirm") },
		ResumeClaim:  func(context.Context, string) error { return w.step("claim") },
		Launch:       func(context.Context, string) error { return w.step("launch") },
		AwaitBinding: func(context.Context, string, string) error { return w.step("await") },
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
	if want := "preflight confirm idle worktree hold assign unassign desired reports idle stop census release"; joined(w) != want {
		t.Fatalf("order = %q, want %q", joined(w), want)
	}
	want := Receipt{Version: ReceiptVersion, AppID: "app1", WorkerID: "w1", SessionID: "s1", From: "orca1", To: "m1", StoppedAt: "2026-12-14T10:00:00Z"}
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
		"unassign fails":                       func(w *world) { w.fail = "unassign" },
		"assign fails":                         func(w *world) { w.fail = "assign" },
		"busy by the stop":                     func(w *world) { w.busyAt = 2 },
		"no report after the unassign":         func(w *world) { w.fail = "reports" },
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

// hadron-cli#3826: the hold lasts from before the assign until the agent is
// gone, so it stays after any failure that leaves the target assigned.
func TestSourceHoldOutlivesAFailedRun3826(t *testing.T) {
	const before = "preflight confirm idle worktree hold"
	for name, tc := range map[string]struct {
		edit func(*world)
		want string
	}{
		"hold fails":            {func(w *world) { w.fail = "hold" }, before},
		"assign fails":          {func(w *world) { w.fail = "assign" }, before + " assign unassign-target release"},
		"assign, target had it": {func(w *world) { w.fail, w.hadTarget = "assign", true }, before + " assign"},
		"unassign fails":        {func(w *world) { w.fail = "unassign" }, before + " assign unassign"},
		"no report":             {func(w *world) { w.fail = "reports" }, before + " assign unassign desired reports"},
		"busy by the stop":      {func(w *world) { w.busyAt = 2 }, before + " assign unassign desired reports idle"},
		"stop left an agent":    {func(w *world) { w.stops = false }, before + " assign unassign desired reports idle stop census"},
	} {
		w := newWorld()
		tc.edit(w)
		if _, err := Source(context.Background(), move, w.source()); err == nil || joined(w) != tc.want {
			t.Errorf("%s: order %q, want %q (err %v)", name, joined(w), tc.want, err)
		}
	}
}

// The move is done once the agent is gone: a hold that will not clear is said,
// and the receipt is still issued.
func TestSourceIssuesTheReceiptWhenTheHoldWillNotClear3826(t *testing.T) {
	w := newWorld()
	w.fail = "release"
	r, err := Source(context.Background(), move, w.source())
	if err != nil || r.Version != ReceiptVersion || !strings.HasSuffix(joined(w), "census release release-failed") {
		t.Fatalf("receipt %+v, err %v, order %q", r, err, joined(w))
	}
}

func TestSourceReleasesTheHoldAfterTheRunIsInterrupted3826(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w := newWorld()
	d := w.source()
	stop := d.Stop
	d.Stop = func(ctx context.Context, dir string) error {
		cancel()
		return stop(ctx, dir)
	}
	if _, err := Source(ctx, move, d); err != nil || !strings.HasSuffix(joined(w), "release") || w.releaseErr != nil {
		t.Fatalf("err %v, order %q, release context %v", err, joined(w), w.releaseErr)
	}
}

func TestSourceNeverStopsABusyAgentOrBeforeTheUnassign(t *testing.T) {
	for _, edit := range []func(*world){
		func(w *world) { w.idleErr = errors.New("busy") },
		func(w *world) { w.running = true },
		func(w *world) { w.fail = "unassign" },
		func(w *world) { w.fail = "worktree" },
		func(w *world) { w.busyAt = 2 },
		func(w *world) { w.fail = "reports" },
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
	return Receipt{Version: ReceiptVersion, AppID: "app1", WorkerID: "w1", SessionID: "s1", From: "orca1", To: "m1", StoppedAt: "2026-12-14T10:00:00Z"}
}

func TestTargetLaunchesAndAwaitsTheSameSession(t *testing.T) {
	w := newWorld()
	w.agents = 0
	res, err := Target(context.Background(), move, receipt(), w.target())
	if err != nil {
		t.Fatal(err)
	}
	if joined(w) != "census confirm census launch await" || res != (Result{SessionID: "s1", Dir: "/dst/wt", Launched: true}) {
		t.Fatalf("%q %+v", joined(w), res)
	}
}

func TestTargetClaimsOnlyForASessionNoLongerLive(t *testing.T) {
	w := newWorld()
	w.agents, w.session.Live = 0, false
	if _, err := Target(context.Background(), move, receipt(), w.target()); err != nil {
		t.Fatal(err)
	}
	if joined(w) != "census confirm census claim launch await" {
		t.Fatalf("%q", joined(w))
	}
}

func TestTargetAlreadyResumedIsANoOp(t *testing.T) {
	w := newWorld()
	w.bound = &Binding{Dir: "/dst/wt", WorkerID: "w1", SessionID: "s1"}
	res, err := Target(context.Background(), move, receipt(), w.target())
	if err != nil || res.Launched || joined(w) != "census" {
		t.Fatalf("%+v %v %q", res, err, joined(w))
	}
}

func TestTargetRefusesToLaunch(t *testing.T) {
	for name, tc := range map[string]struct {
		edit    func(*world)
		receipt func(*Receipt)
		says    string
	}{
		"no receipt":                 {receipt: func(r *Receipt) { *r = Receipt{} }, says: "receipt"},
		"receipt of another version": {receipt: func(r *Receipt) { r.Version = 2 }, says: "receipt"},
		"other worker":               {receipt: func(r *Receipt) { r.WorkerID = "w2" }, says: "receipt"},
		"other source":               {receipt: func(r *Receipt) { r.From = "x" }, says: "receipt"},
		"other target":               {receipt: func(r *Receipt) { r.To = "x" }, says: "receipt"},
		"other app":                  {receipt: func(r *Receipt) { r.AppID = "x" }, says: "receipt"},
		"no stop time":               {receipt: func(r *Receipt) { r.StoppedAt = "" }, says: "receipt"},
		"ended session":              {edit: func(w *world) { w.session.Ended = true }, says: "has ended"},
		"session of another":         {edit: func(w *world) { w.session.WorkerID = "w2" }, says: "another worker"},
		"back on the source":         {edit: func(w *world) { w.assigned["orca1"] = true }, says: "still assigned"},
		"not assigned here":          {edit: func(w *world) { w.assigned = map[string]bool{} }, says: "not assigned"},
		"worktree bound elsewise":    {edit: func(w *world) { w.bound = &Binding{WorkerID: "w2", SessionID: "s9"} }, says: "bound to"},
		"an agent already there":     {edit: func(w *world) { w.agents = 1 }, says: "already runs"},
		"census unreadable":          {edit: func(w *world) { w.fail = "census" }, says: "census failed"},
		"not the target machine":     {edit: func(w *world) { w.fail = "here" }, says: "here failed"},
		"another run holds the tree": {edit: func(w *world) { w.fail = "lock" }, says: "lock failed"},
		"the launch cannot be built": {edit: func(w *world) { w.fail, w.session.Live = "prepare", false }, says: "prepare failed"},
		"bound and no agent":         {edit: func(w *world) { w.bound = &Binding{WorkerID: "w1", SessionID: "s1"} }, says: "no agent runs"},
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
	r := Receipt{Version: ReceiptVersion, AppID: "app1", WorkerID: "w1", SessionID: "s1", From: "orca1", To: "m1", StoppedAt: "2026-12-14T10:00:00Z"}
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

// Before the unassign a failure needs no more than the same command again; after
// it, the run says what to add.
func TestSourceSaysHowToRunAgainOnlyOnceUnassigned(t *testing.T) {
	for step, hinted := range map[string]bool{"assign": false, "unassign": false, "reports": true} {
		w := newWorld()
		w.fail = step
		_, err := Source(context.Background(), move, w.source())
		if err == nil || strings.Contains(err.Error(), "run it again with more") != hinted {
			t.Fatalf("%s: %v", step, err)
		}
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
		stays bool
		fail  string
		had   bool
		want  string
	}{
		"--config source":                       {want: before + " unassign desired reports idle stop census release"},
		"joined source":                         {stays: true, want: before + " desired idle stop census"},
		"--config source, never taken up":       {fail: "placed", want: before + " unassign-target release"},
		"joined source, never taken up":         {stays: true, fail: "placed", want: before + " unassign-target release"},
		"never taken up, target had it":         {fail: "placed", had: true, want: before},
		"joined, never taken up, target had it": {stays: true, fail: "placed", had: true, want: before},
	} {
		w := newWorld()
		w.fail, w.hadTarget = tc.fail, tc.had
		d := w.source()
		d.StaysAssigned = tc.stays
		d.Placed = func(context.Context) error { return w.step("placed") }
		_, err := Source(context.Background(), move, d)
		if (err != nil) != (tc.fail != "") || joined(w) != tc.want {
			t.Errorf("%s: order %q, want %q (err %v)", name, joined(w), tc.want, err)
		}
	}
}
