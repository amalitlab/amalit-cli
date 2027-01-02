package team

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/macterm"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// amalit-cli#4431 stage A: the reset on a Mac with no Orca, with a fake Mac. Nothing runs osascript or reads a real
// process table.

const (
	macTermApp = "/System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal"
	macGrantEr = "execution error: Not authorized to send Apple events to Terminal. (-1743)"
)

var macIdle = strings.Join([]string{
	" ▐▛███▛█   Claude Code v2.1.358",
	"▝▜██████▀  Haiku 5.5 · Claude Team",
	" ▝▝   ▝▝   ~/w",
	"",
	strings.Repeat("─", 100),
	"❯ ",
	strings.Repeat("─", 100),
	"  ⏵⏵ auto mode on (shift+tab to cycle)",
}, "\n")

type macCensusFake struct {
	cwd   string // the agent's directory; "" is this worktree
	calls int
	procs []macterm.Proc
}

func (c *macCensusFake) Procs(context.Context) ([]macterm.Proc, error) {
	c.calls++
	return c.procs, nil
}
func (c *macCensusFake) Agents(ctx context.Context) ([]macterm.Agent, error) {
	wt, _ := clearWorktree(ctx) // the agent runs in this worktree
	if c.cwd != "" {
		wt = c.cwd
	}
	return []macterm.Agent{{PID: 80, TTY: "/dev/ttys005", Start: "s", Family: "claude", Cwd: wt}}, nil
}

type macRun struct {
	mu    sync.Mutex
	calls []string
	tabs  string
	read  string
	err   string
}

func (m *macRun) run(_ context.Context, argv []string) macterm.Result {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := strings.Join(argv, "\n")
	m.calls = append(m.calls, j)
	if m.err != "" {
		return macterm.Result{Code: 1, Stderr: m.err}
	}
	switch {
	case strings.Contains(j, "do script") || strings.Contains(j, "write text"):
		return macterm.Result{Stdout: "wrote|1\n"}
	case strings.Contains(j, "(n as text)"):
		return macterm.Result{Stdout: m.read}
	}
	return macterm.Result{Stdout: m.tabs}
}

func (m *macRun) wrote() bool {
	for _, c := range m.calls {
		if strings.Contains(c, "do script") || strings.Contains(c, "write text") {
			return true
		}
	}
	return false
}

func macProcs() []macterm.Proc {
	return []macterm.Proc{
		{PID: 60, PPID: 1, Command: macTermApp},
		{PID: 70, PPID: 60, TTY: "/dev/ttys005", Command: "login -pf u"},
		{PID: 80, PPID: 70, TTY: "/dev/ttys005", Command: "/Users/u/.local/bin/claude", Foreground: true},
		{PID: 100, PPID: 80, Command: "amalit team session reset-context"},
	}
}

func macSetup(t *testing.T, box string) (*macRun, *macCensusFake, string) {
	t.Helper()
	m := &macRun{tabs: "/dev/ttys005|-\n/dev/ttys006|-\n", read: "1|-\n" + strings.Replace(macIdle, "❯ ", "❯ "+box, 1)}
	c := &macCensusFake{procs: macProcs()}
	log := filepath.Join(t.TempDir(), "Library", "Logs", "amalit", "host-run.log")
	t.Cleanup(SetMacSeamsForTest(true, c, m.run, 100, log))
	return m, c, log
}

func noOrcaTerminal(t *testing.T) {
	t.Helper()
	old := orcaClearTerminal
	orcaClearTerminal = func(context.Context, *cmdutil.Factory, bool) (string, string, string, string) {
		return "", refusalNoTerminal, "", ""
	}
	t.Cleanup(func() { orcaClearTerminal = old })
	t.Setenv(OrcaTerminalHandleEnv, "")
}

func TestMacResetFindsTheTerminalAppWhenOrcaHasNone4431(t *testing.T) {
	noOrcaTerminal(t)
	m, _, _ := macSetup(t, "")
	h, reason, _, _ := clearTerminal(context.Background(), nil, false)
	if reason != "" || h != "mac:Terminal:/dev/ttys005:80" {
		t.Fatalf("handle %q reason %q", h, reason)
	}
	if m.wrote() {
		t.Fatal("finding the terminal writes nothing")
	}
	if macClientFor(h) == nil || macClientFor("term_abc") != nil {
		t.Fatal("a mac handle gets the terminal app's port; an Orca handle does not")
	}
}

func TestMacResetMissingGrantRefusesBeforeAnyWriteAndRecordsIt4431(t *testing.T) {
	noOrcaTerminal(t)
	m, _, logPath := macSetup(t, "")
	m.err = macGrantEr
	h, reason, _, _ := clearTerminal(context.Background(), nil, false)
	if h != "" || reason != refusalGrantTerminal {
		t.Fatalf("handle %q reason %q", h, reason)
	}
	if m.wrote() || len(m.calls) != 1 {
		t.Fatalf("one read, no write: %d calls", len(m.calls))
	}
	err := refuseResetContext(reason)
	msg := err.Error()
	for _, want := range []string{"-1743", "Automation", "Terminal", "Nothing was written", "session shed"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal names %q: %s", want, msg)
		}
	}
	if exitcode.FromError(err) != exitcode.Conflict {
		t.Errorf("a refusal exits non-zero (5): %v", exitcode.FromError(err))
	}
	if !uncurableRefusal(reason) {
		t.Error("waiting does not cure a missing grant: it is said once to whoever the worker reports to")
	}
	logGrantRefusal(reason, time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC))
	raw, rerr := os.ReadFile(logPath)
	if rerr != nil || !strings.Contains(string(raw), "-1743") || !strings.Contains(string(raw), "Terminal") || !strings.Contains(string(raw), "nothing was typed") {
		t.Fatalf("the host agent's log line: %q %v", raw, rerr)
	}
	if fi, _ := os.Stat(logPath); fi == nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the log is private: %v", fi)
	}
}

func TestMacResetRefusesADraftATwinTTYAndAnUnreadableApp4431(t *testing.T) {
	noOrcaTerminal(t)
	m, _, _ := macSetup(t, "half a message")
	if _, reason, _, _ := clearTerminal(context.Background(), nil, false); reason != refusalDraft {
		t.Fatalf("text in the box: %q", reason)
	}
	// The override skips the box, never the finding of the tab.
	if h, reason, _, _ := clearTerminal(context.Background(), nil, true); reason != "" || h == "" {
		t.Fatalf("--no-terminal-check: %q %q", h, reason)
	}
	m.read = "1|-\n" + macIdle
	m.tabs = "/dev/ttys005|-\n/dev/ttys005|-\n"
	if _, reason, _, _ := clearTerminal(context.Background(), nil, true); reason != refusalTTYNotUnique {
		t.Fatalf("two tabs with the agent's tty: %q", reason)
	}
	m.tabs = "/dev/ttys006|-\n"
	if _, reason, _, _ := clearTerminal(context.Background(), nil, true); reason != refusalTTYNotUnique {
		t.Fatalf("no tab with the agent's tty: %q", reason)
	}
	m.tabs = "/dev/ttys005|-\n"
	m.read = "2|-\nx"
	if _, reason, _, _ := clearTerminal(context.Background(), nil, false); reason != refusalAppUnreadable {
		t.Fatalf("a screen that is not one tab's: %q", reason)
	}
	if m.wrote() {
		t.Fatal("no refusal wrote anything")
	}
}

func TestMacPathDoesNotApplyWhereOrcaOrTheMacAreNotInvolved4431(t *testing.T) {
	noOrcaTerminal(t)
	m, c, _ := macSetup(t, "")
	// Orca opened the terminal: its refusal stands and the process table is not read.
	t.Setenv(OrcaTerminalHandleEnv, "term_abc")
	if h, reason, _, _ := clearTerminal(context.Background(), nil, false); h != "" || reason != refusalNoTerminal || c.calls != 0 {
		t.Fatalf("Orca's handle: %q %q calls=%d", h, reason, c.calls)
	}
	t.Setenv(OrcaTerminalHandleEnv, "")
	// Not a Mac.
	t.Cleanup(SetMacSeamsForTest(false, c, m.run, 100, ""))
	if h, reason, _, _ := clearTerminal(context.Background(), nil, false); h != "" || reason != refusalNoTerminal || c.calls != 0 {
		t.Fatalf("not a Mac: %q %q calls=%d", h, reason, c.calls)
	}
	// An Orca ancestor: Orca's path.
	c.procs[0].Command = "/Applications/Orca.app/Contents/MacOS/Orca"
	t.Cleanup(SetMacSeamsForTest(true, c, m.run, 100, ""))
	if _, reason, _, _ := clearTerminal(context.Background(), nil, false); reason != refusalNoTerminal {
		t.Fatalf("an Orca ancestor keeps Orca's refusal: %q", reason)
	}
	// Another refusal of Orca's is not replaced either (a draft in an Orca terminal stays a draft), even where the Mac
	// path WOULD find the terminal (no Orca ancestor, a tab that reads ready).
	c.procs[0].Command = macTermApp
	orcaClearTerminal = func(context.Context, *cmdutil.Factory, bool) (string, string, string, string) {
		return "", refusalDraft, "", ""
	}
	if _, reason, _, _ := clearTerminal(context.Background(), nil, false); reason != refusalDraft {
		t.Fatalf("%q", reason)
	}
	if m.wrote() {
		t.Fatal("nothing was written")
	}
}

func TestHelperStopsBeforeTypingWhenTheGrantWentAway4431(t *testing.T) {
	steps := fakeTyping(t) // any typed step fails the test
	var recorded resetStatus
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	d := clearHelperDeps{
		clock:        orca.TypeClock{Now: func() time.Time { return now }, Sleep: func(context.Context, time.Duration) error { return nil }, Poll: time.Second, Deadline: now.Add(time.Hour)},
		record:       func(s resetStatus) error { recorded = s; return nil },
		now:          func() time.Time { return now },
		grantProblem: func(context.Context) string { return refusalGrantITerm2 },
	}
	req := clearRequest{Version: 1, SessionID: "s", WorkerID: "w", Checkpoint: "c", Handle: "mac:iTerm2:/dev/ttys005:80", Worktree: "/w", StartedAt: now}
	got := runClearHelperWith(context.Background(), d, req)
	if got.Outcome != resetGrantMissing || got.Reason != refusalGrantITerm2 || got.Step != stepCheck || recorded.Outcome != resetGrantMissing {
		t.Fatalf("%+v", got)
	}
	if len(*steps) != 0 {
		t.Fatalf("nothing is typed: %+v", *steps)
	}
}

// The join the unit tests above do not make: the helper, its real deps builder and a real macterm.Port whose app
// refuses the read. Nothing is written to the app, the reset record says grant_missing, and the host log has the line.
func TestHelperThroughThePortRecordsAMissingGrantAndWritesNothing4431(t *testing.T) {
	m := &macRun{err: macGrantEr}
	log := filepath.Join(t.TempDir(), "host-run.log")
	t.Cleanup(SetMacSeamsForTest(true, &macCensusFake{procs: macProcs()}, m.run, 100, log))
	req := clearRequest{Version: 1, SessionID: "s", WorkerID: "w", Checkpoint: "c", Handle: "mac:Terminal:/dev/ttys005:80", Worktree: "/w", StartedAt: time.Now()}
	d := clearHelperDepsFor(nil, bindingLoc{}, req)
	var recorded resetStatus
	d.record = func(st resetStatus) error { recorded = st; return nil }
	d.log = nil
	got := runClearHelperWith(context.Background(), d, req)
	if got.Outcome != resetGrantMissing || recorded.Outcome != resetGrantMissing || got.Reason != refusalGrantTerminal {
		t.Fatalf("%+v", got)
	}
	if m.wrote() {
		t.Fatal("nothing was written to the app")
	}
	b, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(b), "-1743") {
		t.Fatalf("the host log names it: %q %v", b, err)
	}
}

func TestHelperGrantCheckIsSilentForOrcaHandles4431(t *testing.T) {
	m, _, _ := macSetup(t, "")
	if code := macGrantProblem(context.Background(), "term_abc"); code != "" || len(m.calls) != 0 {
		t.Fatalf("an Orca request never touches the terminal app: %q calls=%d", code, len(m.calls))
	}
	m.err = macGrantEr
	if code := macGrantProblem(context.Background(), "mac:Terminal:/dev/ttys005:80"); code != refusalGrantTerminal {
		t.Fatalf("%q", code)
	}
}

func TestDeliveryTerminalsIsTheOrcaClientOffAMac4431(t *testing.T) {
	var orcaOnly macterm.Surface = &macRunFakeSurface{}
	t.Cleanup(SetMacSeamsForTest(false, &macCensusFake{}, (&macRun{}).run, 1, ""))
	if got := deliveryTerminals(orcaOnly, "", nil); got != orcaOnly {
		t.Fatalf("off a Mac delivery is unchanged: %T", got)
	}
	SetMacSeamsForTest(true, &macCensusFake{}, (&macRun{}).run, 1, "")
	u, ok := deliveryTerminals(orcaOnly, "", nil).(*macterm.Union)
	if !ok || u.Orca != orcaOnly || len(u.Ports) != len(macterm.Apps) {
		t.Fatalf("on a Mac: Orca plus both terminal apps: %T", u)
	}
}

type macRunFakeSurface struct{ macterm.Surface }

// A host whose terminal app refused the read (-1743) says so in its status record, with the code, since when and the
// one-time step; `team host status` prints it and --json carries it; a list that answers clears it.
func TestHostStatusNamesAMissingAutomationGrant4431(t *testing.T) {
	dir := t.TempDir()
	cfg := &hostpoller.Config{StateFile: filepath.Join(dir, "state.json"), PollIntervalSeconds: 30, Delivery: hostpoller.DeliveryConfig{Enabled: true, OrcaBin: "/bin/true"}}
	now := time.Date(2027, 1, 2, 13, 0, 0, 0, time.UTC)
	book := delivery.NewStatusBook(cfg.DeliveryStateDir())
	m := &macRun{err: macGrantEr}
	both := append(macProcs(),
		macterm.Proc{PID: 61, PPID: 1, Command: "/Applications/iTerm.app/Contents/MacOS/iTerm2"},
		macterm.Proc{PID: 71, PPID: 61, TTY: "/dev/ttys008", Command: "login -pf u"},
		macterm.Proc{PID: 81, PPID: 71, TTY: "/dev/ttys008", Command: "/Users/u/.local/bin/claude", Foreground: true})
	t.Cleanup(SetMacSeamsForTest(true, &macCensusFake{procs: both}, m.run, 1, filepath.Join(dir, "host-run.log")))
	u, ok := deliveryTerminals(&macRunFakeOrca{}, "", book).(*macterm.Union)
	if !ok {
		t.Fatal("on a Mac delivery types through the union")
	}
	if _, err := u.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := book.Step(now, delivery.StepRead); err != nil {
		t.Fatal(err)
	}
	d := hostDeliveryStatus(cfg, now)
	if len(d.Automation) != 2 {
		t.Fatalf("both apps refused: %+v", d.Automation)
	}
	a := d.Automation[0]
	if a.App != "Terminal" && a.App != "iTerm2" || a.Code != "-1743" || !strings.Contains(a.Setup, "Privacy & Security > Automation") || a.Since == "" {
		t.Fatalf("%+v", a)
	}
	var buf strings.Builder
	writeHostDelivery(&buf, d)
	if !strings.Contains(buf.String(), "macOS Automation is not authorized for Terminal (-1743)") {
		t.Fatalf("the human status names it:\n%s", buf.String())
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "host-run.log")); !strings.Contains(string(raw), "-1743") {
		t.Errorf("the host log has its line: %q", raw)
	}
	// The grant is given: the next list answers and the record clears.
	m.err = ""
	m.tabs = ""
	if _, err := u.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = book.Step(now.Add(time.Minute), delivery.StepRead)
	if d := hostDeliveryStatus(cfg, now.Add(time.Minute)); len(d.Automation) != 0 {
		t.Fatalf("an answering app clears it: %+v", d.Automation)
	}
	if knownMacApp("<script>") != "withheld" || knownMacApp("iTerm2") != "iTerm2" {
		t.Error("a status file's app name is checked before it is printed")
	}
}

type macRunFakeOrca struct{}

func (macRunFakeOrca) List(context.Context) ([]orcaterm.Terminal, error)   { return nil, nil }
func (macRunFakeOrca) ReadScreen(context.Context, string) *orcaterm.Screen { return nil }
func (macRunFakeOrca) Send(context.Context, string, string, orcaterm.SendOptions) orcaterm.Receipt {
	return orcaterm.Receipt{}
}

// An agent in another worktree than the one being reset is refused by the parent, before the checkpoint is written, not
// by the helper after it. A subdirectory or a symlinked path of the same worktree is the same worktree.
func TestMacResetRefusesAnAgentOfAnotherWorktree4431(t *testing.T) {
	_, c, _ := macSetup(t, "")
	c.cwd = "/somewhere/else"
	_, reason, _, _, tried := clearTerminalMac(context.Background(), false)
	if !tried || reason != refusalOtherWorktree {
		t.Fatalf("%q %v", reason, tried)
	}
}

// The status file is a local record a person may have edited: an app or a code in it that this path never writes is
// printed as "withheld", with no control byte, in the DTO and so in both outputs.
func TestHostStatusWithholdsAnEditedAutomationRecord4431(t *testing.T) {
	dir := t.TempDir()
	cfg := &hostpoller.Config{StateFile: filepath.Join(dir, "state.json"), PollIntervalSeconds: 30, Delivery: hostpoller.DeliveryConfig{Enabled: true, OrcaBin: "/bin/true"}}
	now := time.Date(2027, 1, 2, 13, 0, 0, 0, time.UTC)
	book := delivery.NewStatusBook(cfg.DeliveryStateDir())
	book.Automation("evil\x1b[31mapp", "-1\x1b[2Jcode", true, now)
	if err := book.Step(now, delivery.StepRead); err != nil {
		t.Fatal(err)
	}
	d := hostDeliveryStatus(cfg, now)
	if len(d.Automation) != 1 {
		t.Fatalf("%+v", d.Automation)
	}
	a := d.Automation[0]
	for _, v := range []string{a.App, a.Code, a.Setup} {
		if strings.ContainsRune(v, 0x1b) {
			t.Fatalf("a control byte reached the output: %q", v)
		}
	}
	if a.App != "withheld" || a.Code != "withheld" || !strings.Contains(a.Setup, "control withheld") {
		t.Fatalf("%+v", a)
	}
}

// A plain Mac with no Orca is not a failure to report: no "Orca could not be listed" line reaches the host log; an Orca
// that is installed and does not answer is reported.
func TestNoOrcaOnAPlainMacIsNotLoggedAsAFailure4431(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "host-run.log")
	t.Cleanup(SetMacSeamsForTest(true, &macCensusFake{procs: macProcs()}, (&macRun{tabs: "/dev/ttys005|-\n"}).run, 1, log))
	failing := &macRunFailingOrca{}
	installed := filepath.Join(dir, "orca")
	if err := os.WriteFile(installed, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for bin, want := range map[string]bool{filepath.Join(dir, "no-such-orca"): false, installed: true} {
		_ = os.Remove(log)
		SetMacSeamsForTest(true, &macCensusFake{procs: macProcs()}, (&macRun{tabs: "/dev/ttys005|-\n"}).run, 1, log)
		u := deliveryTerminals(failing, bin, nil)
		if _, err := u.List(context.Background()); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(log)
		if got := strings.Contains(string(b), "Orca's terminal list did not answer"); got != want {
			t.Errorf("%s: logged=%v want %v: %q", bin, got, want, b)
		}
	}
}

type macRunFailingOrca struct{ macterm.Surface }

func (macRunFailingOrca) List(context.Context) ([]orcaterm.Terminal, error) {
	return nil, errors.New("orca failed")
}

// What the reset's own finder answers for each thing the terminal app can be, in one table: a grant given and an idle
// prompt finds the handle; every other cell is a named refusal and nothing is written.
func TestMacResetFinderMatrix4431(t *testing.T) {
	for name, c := range map[string]struct {
		err, tabs  string
		box        string
		wantReason string
		wantHandle bool
	}{
		"ready":                   {tabs: "/dev/ttys005|-\n", wantHandle: true},
		"grant missing":           {err: macGrantEr, tabs: "/dev/ttys005|-\n", wantReason: refusalGrantTerminal},
		"app not running":         {err: "execution error: not running (-600)", wantReason: refusalAppNotRunning},
		"script fails":            {err: "execution error: boom (-2700)", wantReason: refusalAppUnreadable},
		"consent pending (-1744)": {err: "execution error: user interaction not allowed (-1744)", wantReason: refusalAppUnreadable},
		"tty on no tab":           {tabs: "/dev/ttys099|-\n", wantReason: refusalTTYNotUnique},
		"tty on two tabs":         {tabs: "/dev/ttys005|-\n/dev/ttys005|-\n", wantReason: refusalTTYNotUnique},
		"draft in the box":        {tabs: "/dev/ttys005|-\n", box: "half-typed", wantReason: refusalDraft},
	} {
		t.Run(name, func(t *testing.T) {
			m, _, _ := macSetup(t, c.box)
			m.tabs, m.err = c.tabs, c.err
			h, reason, _, _, tried := clearTerminalMac(context.Background(), false)
			if !tried || reason != c.wantReason || (h != "") != c.wantHandle {
				t.Fatalf("handle=%q reason=%q tried=%v; want handle=%v reason=%q", h, reason, tried, c.wantHandle, c.wantReason)
			}
			if m.wrote() {
				t.Fatal("a finder never writes")
			}
		})
	}
}

// The no-Orca gate is about Orca only: a Terminal.app list that fails is reported even where Orca is not installed. And
// "installed" reads the configured path, else `orca` on the PATH, else the default name.
func TestNoOrcaGateIsForOrcaOnly4431(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "host-run.log")
	bad := &macRun{tabs: "/dev/ttys005|-\n", err: "execution error: boom (-2700)"}
	t.Cleanup(SetMacSeamsForTest(true, &macCensusFake{procs: macProcs()}, bad.run, 1, log))
	u := deliveryTerminals(&macRunOrcaAnswers{}, filepath.Join(dir, "no-such-orca"), nil)
	if _, err := u.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(log); !strings.Contains(string(b), "tabs of Terminal could not be listed") {
		t.Fatalf("a failing Terminal.app list is logged with no Orca installed: %q", b)
	}
	exe := filepath.Join(dir, "orca")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if macOrcaAbsent(exe) || !macOrcaAbsent(filepath.Join(dir, "nope")) {
		t.Fatal("a path that is there is installed; one that is not, is not")
	}
	t.Setenv("PATH", dir)
	if macOrcaAbsent("") || macOrcaAbsent("orca") {
		t.Fatal("orca on the PATH is installed, and the default name is orca")
	}
	t.Setenv("PATH", t.TempDir())
	if !macOrcaAbsent("") {
		t.Fatal("no orca on the PATH")
	}
}

type macRunOrcaAnswers struct{ macterm.Surface }

func (macRunOrcaAnswers) List(context.Context) ([]orcaterm.Terminal, error) { return nil, nil }
