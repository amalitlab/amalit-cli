package macterm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// amalit-cli#4431 stage A: the terminal-app port, with a fake Mac. Nothing here runs osascript.

const grantErr = "execution error: Not authorized to send Apple events to Terminal. (-1743)"

type fakeMac struct {
	mu     sync.Mutex
	calls  [][]string
	tabs   string // list answer
	read   string // read answer
	write  string // write answer
	result func(argv []string) (Result, bool)
}

func (m *fakeMac) run(_ context.Context, argv []string) Result {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, argv)
	if m.result != nil {
		if r, ok := m.result(argv); ok {
			return r
		}
	}
	j := strings.Join(argv, "\n")
	switch {
	case strings.Contains(j, "do script") || strings.Contains(j, "write text"):
		return Result{Stdout: m.write}
	case strings.Contains(j, `(n as text)`):
		return Result{Stdout: m.read}
	}
	return Result{Stdout: m.tabs}
}

func (m *fakeMac) writes() int {
	n := 0
	for _, c := range m.calls {
		j := strings.Join(c, "\n")
		if strings.Contains(j, "do script") || strings.Contains(j, "write text") {
			n++
		}
	}
	return n
}

type fakeCensus struct {
	agents []Agent
	procs  []Proc
}

func (c fakeCensus) Agents(context.Context) ([]Agent, error) { return c.agents, nil }
func (c fakeCensus) Procs(context.Context) ([]Proc, error)   { return c.procs, nil }

var idleScreen = strings.Join([]string{
	" ▐▛███▛█   Claude Code v2.1.358",
	"▝▜██████▀  Haiku 5.5 · Claude Team",
	" ▝▝   ▝▝   ~/w",
	"",
	strings.Repeat("─", 100),
	"❯ ",
	strings.Repeat("─", 100),
	"  ⏵⏵ auto mode on (shift+tab to cycle)",
}, "\n")

func appExe(app App) string {
	if app == ITerm2 {
		return "/Applications/iTerm.app/Contents/MacOS/iTerm2"
	}
	return "/System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal"
}

func newPort(app App, m *fakeMac) *Port {
	clock := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	p := &Port{App: app, Run: m.run, Census: fakeCensus{
		agents: []Agent{{PID: 80, TTY: "/dev/ttys005", Start: "Sat Jan  2 10:00:00 2027", Family: "claude", Cwd: "/w"}},
		procs:  []Proc{{PID: 70, PPID: 1, Command: appExe(app)}, {PID: 80, PPID: 70, TTY: "/dev/ttys005", Command: "/Users/u/.local/bin/claude", Foreground: true}},
	}}
	p.Now = func() time.Time { return clock }
	p.Sleep = func(_ context.Context, d time.Duration) error { clock = clock.Add(d); return nil }
	return p
}

func TestHandleRoundTripAndRefusals4431(t *testing.T) {
	h := Handle{App: ITerm2, TTY: "/dev/ttys012", PID: 4711}
	got, ok := ParseHandle(h.String())
	if !ok || got != h {
		t.Fatalf("round trip: %+v %v", got, ok)
	}
	for _, bad := range []string{"", "term_abc", "mac:Safari:/dev/ttys1:1", "mac:Terminal:/etc/passwd:1", "mac:Terminal:/dev/ttys001:0", "mac:Terminal:/dev/ttys001"} {
		if _, ok := ParseHandle(bad); ok {
			t.Errorf("%q must not parse", bad)
		}
	}
}

func TestMissingGrantIsReadAsSuchAndWritesNothing4431(t *testing.T) {
	for _, app := range Apps {
		m := &fakeMac{result: func([]string) (Result, bool) { return Result{Code: 1, Stderr: grantErr}, true }}
		p := newPort(app, m)
		if err := p.CheckGrant(context.Background()); !errors.Is(err, ErrGrantMissing) {
			t.Fatalf("%s: %v", app, err)
		}
		rec := p.Send(context.Background(), Handle{App: app, TTY: "/dev/ttys005", PID: 80}.String(), "/clear", orcaterm.SendOptions{})
		if rec.Accepted || rec.ErrCode != "AUTOMATION_NOT_AUTHORIZED" || rec.Class != orcaterm.ReplyRefused {
			t.Fatalf("%s: a send without the grant is refused: %+v", app, rec)
		}
		if p.ReadScreen(context.Background(), Handle{App: app, TTY: "/dev/ttys005", PID: 80}.String()) != nil {
			t.Fatalf("%s: a screen cannot be read without the grant", app)
		}
	}
}

func TestClassifyTheOtherFailures4431(t *testing.T) {
	cases := map[string]error{
		"execution error: Application isn’t running. (-600)": ErrNotRunning,
		"execution error: something else (-1)":               ErrScript,
	}
	for stderr, want := range cases {
		if err := classify(Result{Code: 1, Stderr: stderr}); !errors.Is(err, want) {
			t.Errorf("%q: %v", stderr, err)
		}
	}
	if classify(Result{Killed: true}) != ErrScript || classify(Result{ExecFailed: true}) != ErrScript || classify(Result{}) != nil {
		t.Error("a killed or unstartable run is a script failure; a clean one is none")
	}
}

// The text is an argument of the script, never part of its source, and the tty is too.
func TestTextAndTTYNeverEnterTheScriptSource4431(t *testing.T) {
	for _, app := range Apps {
		argv := writeScript(app, "/dev/ttys005", `-e do shell script "rm -rf ~"`, true)
		src := strings.Join(argv[:len(argv)-2], "\n")
		if strings.Contains(src, "rm -rf") || strings.Contains(src, "ttys005") {
			t.Errorf("%s: text or tty in the script source:\n%s", app, src)
		}
		if argv[len(argv)-2] != "x/dev/ttys005" || !strings.HasPrefix(argv[len(argv)-1], "x-e ") {
			t.Errorf("%s: the arguments are the x-prefixed tty and text: %q", app, argv[len(argv)-2:])
		}
		if !strings.Contains(src, "if n is not 1") {
			t.Errorf("%s: the write must be guarded by the exact-match count", app)
		}
	}
}

func TestListFiltersAndMarksWritable4431(t *testing.T) {
	m := &fakeMac{tabs: "/dev/ttys005|-\n/dev/ttys006|-\n"}
	p := newPort(Terminal, m)
	p.Census = fakeCensus{agents: []Agent{
		{PID: 80, TTY: "/dev/ttys005", Family: "claude", Cwd: "/w", Start: "s"},
		{PID: 81, TTY: "/dev/ttys099", Family: "codex", Cwd: "/v", Start: "s"}, // another app's tab: not listed
	}, procs: []Proc{{PID: 70, PPID: 1, Command: appExe(Terminal)}, {PID: 80, PPID: 70, TTY: "/dev/ttys005", Command: "/u/claude", Foreground: true}}}
	terms, err := p.List(context.Background())
	if err != nil || len(terms) != 1 {
		t.Fatalf("one agent tab of this app: %+v %v", terms, err)
	}
	if !terms[0].Writable || terms[0].Identity() != "claude" || terms[0].WorktreePath != "/w" || terms[0].IncarnationID != "80.s" {
		t.Fatalf("%+v", terms[0])
	}
	// The same tty on two tabs: not writable, so nothing can be typed into it.
	m.tabs = "/dev/ttys005|-\n/dev/ttys005|-\n"
	terms, _ = p.List(context.Background())
	if len(terms) != 1 || terms[0].Writable {
		t.Fatalf("two tabs with one tty: %+v", terms)
	}
	// iTerm2 producing output: not writable (is processing must be false).
	m.tabs = "/dev/ttys005|true\n"
	it := newPort(ITerm2, m)
	terms, _ = it.List(context.Background())
	if len(terms) != 1 || terms[0].Writable {
		t.Fatalf("a processing iTerm2 session: %+v", terms)
	}
}

func TestReadScreenNeedsExactlyOneTab4431(t *testing.T) {
	m := &fakeMac{read: "1|-\n" + idleScreen}
	p := newPort(Terminal, m)
	h := Handle{App: Terminal, TTY: "/dev/ttys005", PID: 80}.String()
	sc := p.ReadScreen(context.Background(), h)
	if sc == nil || sc.Source != orcaterm.SourceScreen || len(sc.Tail) == 0 || !strings.Contains(strings.Join(sc.Tail, "\n"), "❯") {
		t.Fatalf("%+v", sc)
	}
	for _, ans := range []string{"0|-\n" + idleScreen, "2|-\n" + idleScreen, "garbage"} {
		m.read = ans
		if p.ReadScreen(context.Background(), h) != nil {
			t.Errorf("answer %.12q must not give a screen", ans)
		}
	}
	if p.ReadScreen(context.Background(), Handle{App: ITerm2, TTY: "/dev/ttys005", PID: 80}.String()) != nil {
		t.Error("another app's handle is not this port's")
	}
}

func TestSendRefusesWhatItCannotWriteExactly4431(t *testing.T) {
	m := &fakeMac{write: "wrote|1\n"}
	p := newPort(Terminal, m)
	h := Handle{App: Terminal, TTY: "/dev/ttys005", PID: 80}.String()
	for name, c := range map[string]struct {
		text string
		o    orcaterm.SendOptions
	}{
		"multi-line":               {"a\nb", orcaterm.SendOptions{}},
		"escape":                   {"a\x1b[2Jb", orcaterm.SendOptions{}},
		"ctrl-c":                   {"a\x03", orcaterm.SendOptions{}},
		"tab":                      {"a\tb", orcaterm.SendOptions{}},
		"delete":                   {"a\x7f", orcaterm.SendOptions{}},
		"carriage":                 {"a\rb", orcaterm.SendOptions{}},
		"interrupt":                {"x", orcaterm.SendOptions{Interrupt: true}},
		"no-enter on Terminal.app": {"x", orcaterm.SendOptions{NoEnter: true}},
	} {
		if r := p.Send(context.Background(), h, c.text, c.o); r.Accepted || r.ErrCode != "UNSUPPORTED" {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if r := p.Send(context.Background(), "term_abc", "x", orcaterm.SendOptions{}); r.Accepted {
		t.Error("an Orca handle is not this port's")
	}
	if m.writes() != 0 {
		t.Fatalf("nothing above may reach the app: %d", m.writes())
	}
}

func TestSendWritesOnceAndReportsTheTurn4431(t *testing.T) {
	busy := strings.Join([]string{" ▐▛███▛█   Claude Code v2.1.358", "", "✻ Working… (3s · esc to interrupt)", strings.Repeat("─", 100), "❯ ", strings.Repeat("─", 100), "  ⏵⏵ auto mode on (shift+tab to cycle)"}, "\n")
	m := &fakeMac{write: "wrote|1\n", read: "1|-\n" + busy}
	p := newPort(Terminal, m)
	h := Handle{App: Terminal, TTY: "/dev/ttys005", PID: 80}.String()
	r := p.Send(context.Background(), h, "hello", orcaterm.SendOptions{})
	if !r.Accepted || r.Class != orcaterm.ReplyAccepted || m.writes() != 1 {
		t.Fatalf("%+v writes=%d", r, m.writes())
	}
	if !r.TurnStarted {
		t.Errorf("the agent shows a running turn after the write: %+v", r)
	}
	m.read = "1|-\n" + idleScreen // still idle: no turn
	if r := p.Send(context.Background(), h, "hello", orcaterm.SendOptions{}); !r.Accepted || r.TurnStarted {
		t.Errorf("an idle screen after the write is no started turn: %+v", r)
	}
}

func TestSendWhenTheTTYIsNotUniqueOrBusyWritesNothing4431(t *testing.T) {
	m := &fakeMac{write: "refused|2|false\n"}
	p := newPort(Terminal, m)
	r := p.Send(context.Background(), Handle{App: Terminal, TTY: "/dev/ttys005", PID: 80}.String(), "/clear", orcaterm.SendOptions{})
	if r.Accepted || r.ErrCode != "TTY_NOT_UNIQUE_OR_BUSY" || r.Class != orcaterm.ReplyRefused {
		t.Fatalf("%+v", r)
	}
}

func TestSendWithALostReplyIsNotARefusal4431(t *testing.T) {
	m := &fakeMac{result: func([]string) (Result, bool) { return Result{Killed: true}, true }}
	p := newPort(ITerm2, m)
	r := p.Send(context.Background(), Handle{App: ITerm2, TTY: "/dev/ttys005", PID: 80}.String(), "/clear", orcaterm.SendOptions{})
	if r.Accepted || !r.ReplyLost() {
		t.Fatalf("a killed script may have typed: %+v", r)
	}
}

func TestFindTarget4431(t *testing.T) {
	term := "/System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal"
	procs := []Proc{
		{PID: 60, PPID: 1, Command: term},
		{PID: 70, PPID: 60, TTY: "/dev/ttys005", Command: "login -pf u"},
		{PID: 75, PPID: 70, TTY: "/dev/ttys005", Command: "-zsh"},
		{PID: 80, PPID: 75, TTY: "/dev/ttys005", Command: "/Users/u/.local/bin/claude --model x"},
		{PID: 90, PPID: 80, TTY: "/dev/ttys005", Command: "/bin/bash -c amalit team session reset-context"},
		{PID: 100, PPID: 90, Command: "amalit team session reset-context"},
	}
	tg, ok := FindTarget(procs, 100)
	if !ok || tg.App != Terminal || tg.AgentPID != 80 || tg.TTY != "/dev/ttys005" || tg.Family != "claude" {
		t.Fatalf("%+v %v", tg, ok)
	}
	// iTerm2 runs its sessions under iTermServer.
	procs[0].Command = "/Applications/iTerm.app/Contents/MacOS/iTermServer-3.6.0 /x"
	if tg, ok := FindTarget(procs, 100); !ok || tg.App != ITerm2 {
		t.Fatalf("iTerm2: %+v %v", tg, ok)
	}
	// Orca runs the agent: that is #4422's path, never this one.
	procs[0].Command = "/Applications/Orca.app/Contents/MacOS/Orca"
	if _, ok := FindTarget(procs, 100); ok {
		t.Error("an Orca ancestor means the Orca path")
	}
	// Another terminal app is not supported.
	procs[0].Command = "/Applications/Ghostty.app/Contents/MacOS/ghostty"
	if _, ok := FindTarget(procs, 100); ok {
		t.Error("an unsupported app is refused")
	}
	// No agent above the asker.
	if _, ok := FindTarget(procs[:1], 60); ok {
		t.Error("no agent")
	}
	// A cycle in the table ends.
	cyc := []Proc{{PID: 5, PPID: 6, Command: "a"}, {PID: 6, PPID: 5, Command: "b"}}
	if _, ok := FindTarget(cyc, 5); ok {
		t.Error("a cycle finds nothing")
	}
}

func TestParsePS4431(t *testing.T) {
	out := "  80    75 S+ ttys005 Sat Jan  2 10:00:00 2027 /Users/u/.local/bin/claude --model x\n 1 0 Ss ?? Sat Jan  2 09:00:00 2027 /sbin/launchd\n 81 75 T ttys006 Sat Jan  2 10:00:00 2027 /Users/u/.local/bin/claude\n 82 75 T+ ttys007 Sat Jan  2 10:00:00 2027 /Users/u/.local/bin/claude\n garbage\n"
	ps := parsePS(out)
	if len(ps) != 4 || !ps[0].Foreground || ps[2].Foreground || ps[3].Foreground || ps[0].TTY != "/dev/ttys005" || ps[0].Start != "Sat Jan 2 10:00:00 2027" || ps[1].TTY != "" || FamilyOf(ps[0].Command) != "claude" {
		t.Fatalf("%+v", ps)
	}
}

// The write scripts, whole. A test that only looks for a substring leaves "n is not 1 and busy", a dropped tty test in
// the write loop, or an unstripped payload green (the SECURITY and LOCAL seats of #4832 each found one), and the script is
// never run here. So the text is pinned line by line: a change to it is a change to this file, read by a person.
func TestTheWriteScriptsArePinnedWhole4431(t *testing.T) {
	want := map[App][]string{
		Terminal: {
			"osascript",
			"-e", "on run argv",
			"-e", `if not (application "Terminal" is running) then error "not running" number -600`,
			"-e", "set want to text 2 thru -1 of (item 1 of argv)",
			"-e", `set payload to ""`,
			"-e", "if (length of (item 2 of argv)) > 1 then set payload to text 2 thru -1 of (item 2 of argv)",
			"-e", "set n to 0",
			"-e", "set busy to false",
			"-e", `tell application "Terminal"`,
			"-e", "repeat with wi from 1 to (count of windows)",
			"-e", "repeat with ti from 1 to (count of tabs of window wi)",
			"-e", "if (tty of tab ti of window wi) is want then set n to n + 1",
			"-e", "end repeat",
			"-e", "end repeat",
			"-e", "end tell",
			"-e", `if n is not 1 or busy then return "refused|" & (n as text) & "|" & (busy as text)`,
			"-e", `tell application "Terminal"`,
			"-e", "repeat with wi from 1 to (count of windows)",
			"-e", "repeat with ti from 1 to (count of tabs of window wi)",
			"-e", "if (tty of tab ti of window wi) is want then do script payload in tab ti of window wi",
			"-e", "end repeat",
			"-e", "end repeat",
			"-e", "end tell",
			"-e", `return "wrote|1"`,
			"-e", "end run",
			"x/dev/ttys005", "xhello",
		},
		ITerm2: {
			"osascript",
			"-e", "on run argv",
			"-e", `if not (application "iTerm2" is running) then error "not running" number -600`,
			"-e", "set want to text 2 thru -1 of (item 1 of argv)",
			"-e", `set payload to ""`,
			"-e", "if (length of (item 2 of argv)) > 1 then set payload to text 2 thru -1 of (item 2 of argv)",
			"-e", "set n to 0",
			"-e", "set busy to false",
			"-e", `tell application "iTerm2"`,
			"-e", "repeat with wi from 1 to (count of windows)",
			"-e", "repeat with ti from 1 to (count of tabs of window wi)",
			"-e", "repeat with si from 1 to (count of sessions of tab ti of window wi)",
			"-e", "if (tty of session si of tab ti of window wi) is want then set n to n + 1",
			"-e", "end repeat",
			"-e", "end repeat",
			"-e", "end repeat",
			"-e", "end tell",
			"-e", `tell application "iTerm2"`,
			"-e", "repeat with wi from 1 to (count of windows)",
			"-e", "repeat with ti from 1 to (count of tabs of window wi)",
			"-e", "repeat with si from 1 to (count of sessions of tab ti of window wi)",
			"-e", "if (tty of session si of tab ti of window wi) is want then set busy to (is processing of session si of tab ti of window wi)",
			"-e", "end repeat",
			"-e", "end repeat",
			"-e", "end repeat",
			"-e", "end tell",
			"-e", `if n is not 1 or busy then return "refused|" & (n as text) & "|" & (busy as text)`,
			"-e", `tell application "iTerm2"`,
			"-e", "repeat with wi from 1 to (count of windows)",
			"-e", "repeat with ti from 1 to (count of tabs of window wi)",
			"-e", "repeat with si from 1 to (count of sessions of tab ti of window wi)",
			"-e", "if (tty of session si of tab ti of window wi) is want then",
			"-e", "tell session si of tab ti of window wi to write text payload newline yes",
			"-e", "end if",
			"-e", "end repeat",
			"-e", "end repeat",
			"-e", "end repeat",
			"-e", "end tell",
			"-e", `return "wrote|1"`,
			"-e", "end run",
			"x/dev/ttys005", "xhello",
		},
	}
	for app, lines := range want {
		got := writeScript(app, "/dev/ttys005", "hello", true)
		if strings.Join(got, "\x00") != strings.Join(lines, "\x00") {
			t.Errorf("%s: the write script changed.\n got: %q\nwant: %q", app, got, lines)
		}
	}
	// The same scripts with no Return are the iTerm2 one with "newline no"; Terminal.app has no such write.
	if got := writeScript(ITerm2, "/dev/ttys005", "hello", false); !strings.Contains(strings.Join(got, "\n"), "write text payload newline no") {
		t.Errorf("no-Return write: %q", got)
	}
}

func TestSendWritesOnlyWhileTheAgentStillRunsOnItsTTY4431(t *testing.T) {
	h := Handle{App: Terminal, TTY: "/dev/ttys005", PID: 80}.String()
	for name, procs := range map[string][]Proc{
		"the agent exited":        {},
		"its pid is a shell now":  {{PID: 80, TTY: "/dev/ttys005", Command: "-zsh"}},
		"it moved to another tty": {{PID: 80, TTY: "/dev/ttys006", Command: "/u/claude"}},
	} {
		m := &fakeMac{write: "wrote|1\n"}
		p := newPort(Terminal, m)
		p.Census = fakeCensus{procs: procs}
		if r := p.Send(context.Background(), h, "/clear", orcaterm.SendOptions{}); r.Accepted || r.ErrCode != "AGENT_GONE" || m.writes() != 0 {
			t.Errorf("%s: %+v writes=%d", name, r, m.writes())
		}
	}
}

// The app is the executable, never a word inside an argument.
func TestAppOfReadsTheExecutableOnly4431(t *testing.T) {
	for cmd, want := range map[string]App{
		"/System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal":                   Terminal,
		"/Applications/iTerm.app/Contents/MacOS/iTerm2 --server":                                ITerm2,
		"/Applications/iTerm.app/Contents/MacOS/iTermServer-3.6.0 /var/folders/x":               ITerm2,
		`/bin/bash -c echo /System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal`: "",
		"/Users/u/bin/claude --add-dir /Applications/iTerm.app/Contents/MacOS/iTerm2":           "",
		"/usr/bin/grep /Applications/iTerm.app/Contents/MacOS/iTerm2 x":                         "",
		"Terminal": "",
	} {
		if got := AppOf(cmd); got != want {
			t.Errorf("%q: %q want %q", cmd, got, want)
		}
	}
}

// A stopped agent (Ctrl-Z) is a shell's job: a line typed then would run as a shell command. And an app that is not open,
// or holds none of our agents, is never sent an Apple Event (it would launch it, or make the system ask where it is).
func TestNoWriteToAStoppedAgentAndNoEventToAClosedApp4431(t *testing.T) {
	m := &fakeMac{tabs: "/dev/ttys005|-\n", write: "wrote|1\n", read: "1|-\n" + idleScreen}
	p := newPort(Terminal, m)
	h := Handle{App: Terminal, TTY: "/dev/ttys005", PID: 80}.String()
	p.Census = fakeCensus{procs: []Proc{{PID: 70, PPID: 1, Command: appExe(Terminal)}, {PID: 80, PPID: 70, TTY: "/dev/ttys005", Command: "/u/claude", Foreground: false}}}
	if r := p.Send(context.Background(), h, "wake", orcaterm.SendOptions{}); r.Accepted || m.writes() != 0 {
		t.Fatalf("a stopped agent is not typed into: %+v writes=%d", r, m.writes())
	}
	p.Census = fakeCensus{procs: []Proc{{PID: 80, PPID: 1, TTY: "/dev/ttys005", Command: "/u/claude", Foreground: true}}}
	m.calls = nil
	if _, err := p.Tabs(context.Background()); !errors.Is(err, ErrNotRunning) || len(m.calls) != 0 {
		t.Fatalf("an app that is not open is not asked: %v calls=%d", err, len(m.calls))
	}
	if p.Hosts(context.Background()) {
		t.Fatal("an agent outside the app is not the app's")
	}
}

// The worktree an agent is in is the root of its git worktree: a subdirectory, or a symlinked path, is the same one.
func TestWorktreeRootIsTheGitRootThroughSubdirsAndSymlinks4431(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(root, "a", "b"), link); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{root, filepath.Join(root, "a", "b"), link} {
		if got := WorktreeRoot(d); got != root {
			t.Errorf("%s: %s want %s", d, got, root)
		}
	}
	if WorktreeRoot("") != "" {
		t.Error("empty stays empty")
	}
}

// A bare Return, a line separator and a tab with no tty are each handled: the first two refused, the last skipped.
func TestBareReturnSeparatorsAndTtylessTabs4431(t *testing.T) {
	m := &fakeMac{tabs: "/dev/ttys005|-\n", write: "wrote|1\n", read: "1|-\n" + idleScreen}
	p := newPort(Terminal, m)
	h := Handle{App: Terminal, TTY: "/dev/ttys005", PID: 80}.String()
	for name, o := range map[string]struct {
		text string
		o    orcaterm.SendOptions
	}{"empty": {"", orcaterm.SendOptions{}}, "U+2028": {"a\u2028b", orcaterm.SendOptions{}}, "U+2029": {"a\u2029b", orcaterm.SendOptions{}}} {
		if r := p.Send(context.Background(), h, o.text, o.o); r.Accepted || m.writes() != 0 {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if got := parseTabs("missing value|-\n/dev/ttys005|true\n"); len(got) != 1 || got[0].TTY != "/dev/ttys005" {
		t.Fatalf("%+v", got)
	}
}

// delivery's own Return (EnterOnly) is written as a bare Return: the payload is empty, and the script does not take
// `text 2 thru -1` of a one-character argument.
func TestEnterOnlyIsAWritableBareReturn4431(t *testing.T) {
	m := &fakeMac{tabs: "/dev/ttys005|-\n", write: "wrote|1\n", read: "1|-\n" + idleScreen}
	p := newPort(Terminal, m)
	h := Handle{App: Terminal, TTY: "/dev/ttys005", PID: 80}.String()
	if r := p.Send(context.Background(), h, "ignored", orcaterm.SendOptions{EnterOnly: true}); !r.Accepted || m.writes() != 1 {
		t.Fatalf("%+v writes=%d", r, m.writes())
	}
	found := false
	for _, c := range m.calls {
		if c[len(c)-1] == "x" && c[len(c)-2] == "x/dev/ttys005" {
			found = true
		}
	}
	if !found {
		t.Fatal("an empty payload is the argument \"x\" alone")
	}
}

// A home directory that is itself a git repository (dotfiles) is not the worktree of a directory under it.
func TestWorktreeRootStopsAtHome4431(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "Documents", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	d := filepath.Join(home, "Documents", "x")
	if got := WorktreeRoot(d); got != d {
		t.Fatalf("%s want %s", got, d)
	}
}

// A process table that cannot be read is not "the agent is still there": nothing is written.
type failingProcs struct{ fakeCensus }

func (failingProcs) Procs(context.Context) ([]Proc, error) { return nil, errors.New("ps failed") }

func TestNoWriteWhenTheProcessTableCannotBeRead4431(t *testing.T) {
	m := &fakeMac{tabs: "/dev/ttys005|-\n", write: "wrote|1\n", read: "1|-\n" + idleScreen}
	p := newPort(Terminal, m)
	p.Census = failingProcs{}
	h := Handle{App: Terminal, TTY: "/dev/ttys005", PID: 80}.String()
	if r := p.Send(context.Background(), h, "wake", orcaterm.SendOptions{}); r.Accepted || r.ErrCode != "AGENT_GONE" || m.writes() != 0 {
		t.Fatalf("%+v writes=%d", r, m.writes())
	}
}

// A bare Return is a write like any other: into a tab whose agent is gone or stopped it would run the shell's line.
func TestBareReturnWritesNothingWhenTheAgentIsGone4431(t *testing.T) {
	m := &fakeMac{tabs: "/dev/ttys005|-\n", write: "wrote|1\n", read: "1|-\n" + idleScreen}
	p := newPort(Terminal, m)
	p.Census = fakeCensus{procs: []Proc{{PID: 70, PPID: 1, Command: appExe(Terminal)}, {PID: 80, PPID: 70, TTY: "/dev/ttys005", Command: "/u/claude", Foreground: false}}}
	h := Handle{App: Terminal, TTY: "/dev/ttys005", PID: 80}.String()
	if r := p.Send(context.Background(), h, "", orcaterm.SendOptions{EnterOnly: true}); r.Accepted || r.ErrCode != "AGENT_GONE" || m.writes() != 0 {
		t.Fatalf("%+v writes=%d", r, m.writes())
	}
}

// Output that is not a tab list at all is a failed read, not an empty list; a symlinked home still guards the dotfiles repo.
func TestMalformedTabListIsAnErrorAndASymlinkedHomeStillGuards4431(t *testing.T) {
	m := &fakeMac{tabs: "garbage without a tty\n"}
	if _, err := newPort(Terminal, m).Tabs(context.Background()); !errors.Is(err, ErrScript) {
		t.Fatalf("%v", err)
	}
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", link)
	if err := os.MkdirAll(filepath.Join(real, "Documents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(real, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	d := filepath.Join(real, "Documents")
	if got := WorktreeRoot(d); got != d {
		t.Fatalf("%s want %s", got, d)
	}
}
