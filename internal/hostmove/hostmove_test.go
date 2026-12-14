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
		Unassign:       func(context.Context) error { return w.step("unassign") },
		Assign:         func(context.Context) error { return w.step("assign") },
		SourceStillRuns: func(context.Context) (bool, error) {
			return w.running, w.step("desired")
		},
		WaitIdle: func(context.Context, string) error { w.log = append(w.log, "idle"); return w.idleErr },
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
	if want := "preflight confirm worktree unassign assign desired idle stop census"; joined(w) != want {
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

func TestSourceNeverStopsABusyAgentOrBeforeTheUnassign(t *testing.T) {
	for _, edit := range []func(*world){
		func(w *world) { w.idleErr = errors.New("busy") },
		func(w *world) { w.running = true },
		func(w *world) { w.fail = "unassign" },
		func(w *world) { w.fail = "worktree" },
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
	if joined(w) != "census confirm launch await" || res != (Result{SessionID: "s1", Dir: "/dst/wt", Launched: true}) {
		t.Fatalf("%q %+v", joined(w), res)
	}
}

func TestTargetClaimsOnlyForASessionNoLongerLive(t *testing.T) {
	w := newWorld()
	w.agents, w.session.Live = 0, false
	if _, err := Target(context.Background(), move, receipt(), w.target()); err != nil {
		t.Fatal(err)
	}
	if joined(w) != "census confirm claim launch await" {
		t.Fatalf("%q", joined(w))
	}
}

func TestTargetAlreadyResumedIsANoOp(t *testing.T) {
	w := newWorld()
	w.bound = &Binding{Dir: "/dst/wt", WorkerID: "w1", SessionID: "s1"}
	res, err := Target(context.Background(), move, receipt(), w.target())
	if err != nil || res.Launched || len(w.log) != 0 {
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
