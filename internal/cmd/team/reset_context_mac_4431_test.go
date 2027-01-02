package team

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/macterm"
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
	calls int
	procs []macterm.Proc
}

func (c *macCensusFake) Procs(context.Context) ([]macterm.Proc, error) {
	c.calls++
	return c.procs, nil
}
func (c *macCensusFake) Agents(context.Context) ([]macterm.Agent, error) {
	return []macterm.Agent{{PID: 80, TTY: "/dev/ttys005", Start: "s", Family: "claude", Cwd: "/w"}}, nil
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
		{PID: 80, PPID: 70, TTY: "/dev/ttys005", Command: "/Users/u/.local/bin/claude"},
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
	if rerr != nil || !strings.Contains(string(raw), "-1743") || !strings.Contains(string(raw), "Terminal") || !strings.Contains(string(raw), "nothing was written") {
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
	m.read = "1|-\n" + strings.Replace(macIdle, "❯ ", "❯ ", 1)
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
	// Another refusal of Orca's is not replaced either (a draft in an Orca terminal stays a draft).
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
	if got := deliveryTerminals(orcaOnly); got != orcaOnly {
		t.Fatalf("off a Mac delivery is unchanged: %T", got)
	}
	SetMacSeamsForTest(true, &macCensusFake{}, (&macRun{}).run, 1, "")
	u, ok := deliveryTerminals(orcaOnly).(*macterm.Union)
	if !ok || u.Orca != orcaOnly || len(u.Ports) != len(macterm.Apps) {
		t.Fatalf("on a Mac: Orca plus both terminal apps: %T", u)
	}
}

type macRunFakeSurface struct{ macterm.Surface }
