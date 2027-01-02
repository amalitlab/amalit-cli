// Package macterm types into an agent's terminal on a Mac that is not running Orca: Terminal.app and iTerm2, through
// their AppleScript interfaces (amalit-cli#4431, stage A).
//
// It offers the same three calls the Orca client does (List, ReadScreen, Send), so the reset helper and delivery use it
// where they use Orca, and every check they make before typing (the exact terminal, the agent, the prompt box, a dialog)
// is the one they already make.
//
// What it needs: a one-time macOS Automation grant per terminal app (System Settings > Privacy & Security > Automation:
// allow the amalit binary to control Terminal / iTerm2). Without it the first Apple Event fails with -1743, which is
// read as ErrGrantMissing; that first event is a READ, so nothing has been written. It never asks for the grant: a
// missing one is the person's setup step, named in the refusal.
//
// Exact writes. Each write goes to the one tab whose `tty` equals the agent's tty, and only when exactly one tab has
// it; the count and the write are one script run, so no other tab is ever written. The text travels as an argument of
// the script, never spliced into its source. What is typed is decided by the callers (the clear command, the recovery
// line, a wake line).
//
// Unverified on a real Mac at this PR (the real-Mac run is cli#4142's): that `do script` / `write text` reach the
// agent's TUI as typed input and Return submits, and how `contents` shows an idle prompt on each app. The tests run the
// scripts' outputs through a fake runner.
package macterm

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// App is a terminal application this package can drive.
type App string

const (
	Terminal App = "Terminal"
	ITerm2   App = "iTerm2"
)

// Apps is every app, in the order a census tries them.
var Apps = []App{Terminal, ITerm2}

// Errors. Each says what became of the call and none carries screen text.
var (
	// ErrGrantMissing: macOS refused the Apple Event (-1743). Nothing was written.
	ErrGrantMissing = errors.New("macOS Automation is not authorized for this app (-1743)")
	// ErrNotRunning: the app is not running, so it has no tab to read.
	ErrNotRunning = errors.New("the terminal app is not running")
	// ErrScript: the script failed for any other reason.
	ErrScript = errors.New("the terminal app's script failed")
	// ErrTTY: no tab, or more than one, has the agent's tty.
	ErrTTY = errors.New("the agent's tty matches no tab, or more than one")
)

// GrantCode is the error code a refusal names for a missing grant.
const GrantCode = "-1743"

// Result is one script run.
type Result struct {
	Code       int
	Stdout     string
	Stderr     string
	Killed     bool
	ExecFailed bool
}

// Runner runs argv (argv[0] is "osascript") and returns what it printed. A variable seam: tests stand in for the Mac.
type Runner func(ctx context.Context, argv []string) Result

// ScriptTimeout bounds one script run.
const ScriptTimeout = 20 * time.Second

// ExecRunner is the real runner. It runs only osascript, with `-e` lines, and never a shell.
func ExecRunner() Runner {
	return func(ctx context.Context, argv []string) Result {
		if len(argv) < 2 || argv[0] != "osascript" || argv[1] != "-e" {
			return Result{ExecFailed: true}
		}
		ctx, cancel := context.WithTimeout(ctx, ScriptTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "osascript", argv[1:]...) // #nosec G204 -- fixed binary; the text is an argument of a fixed script
		var out, errb strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		res := Result{Stdout: out.String(), Stderr: errb.String()}
		if err != nil {
			var ee *exec.ExitError
			switch {
			case ctx.Err() != nil:
				res.Killed = true
			case errors.As(err, &ee):
				res.Code = ee.ExitCode()
			default:
				res.ExecFailed = true
			}
		}
		return res
	}
}

// classify turns a failed run into one of the errors above.
func classify(r Result) error {
	if !r.Killed && !r.ExecFailed && r.Code == 0 {
		return nil
	}
	low := strings.ToLower(r.Stderr)
	switch {
	case strings.Contains(r.Stderr, "(-1743)") || strings.Contains(low, "not authorized to send apple events"):
		return ErrGrantMissing
	case strings.Contains(r.Stderr, "(-600)") || strings.Contains(low, "isn’t running") || strings.Contains(low, "isn't running"):
		return ErrNotRunning
	}
	return ErrScript
}

// ---- the scripts ----

// Each script takes its arguments from `argv`. A text argument is prefixed by one "x" the script strips, so a text that
// starts with "-" is never read as an option by osascript.

// loopLines is the loop over every tab of the app, calling the visit lines with @S replaced by a specifier of the tab, written
// out from the indexes ("tab ti of window wi"). The loop variable is never a reference to a tab: `contents of <variable>` is
// AppleScript's dereference of the variable, not the tab's property, and the property is what is wanted.
func loopLines(app App, visit []string) []string {
	var l []string
	spec := "tab ti of window wi"
	if app == ITerm2 {
		spec = "session si of tab ti of window wi"
	}
	sub := make([]string, len(visit))
	for k, v := range visit {
		sub[k] = strings.ReplaceAll(v, "@S", spec)
	}
	l = append(l, `tell application "`+string(app)+`"`, `repeat with wi from 1 to (count of windows)`, `repeat with ti from 1 to (count of tabs of window wi)`)
	if app == ITerm2 {
		l = append(l, `repeat with si from 1 to (count of sessions of tab ti of window wi)`)
	}
	l = append(l, sub...)
	if app == ITerm2 {
		l = append(l, `end repeat`)
	}
	l = append(l, `end repeat`, `end repeat`, `end tell`)
	return l
}

func procExpr(app App) string {
	if app == ITerm2 {
		return `(is processing of @S) as text`
	}
	return `"-"`
}

// script builds the osascript argv. Every script that touches an app first checks the app is RUNNING, with an event
// that neither needs the grant nor launches it: a terminal app that is not open is never started by a read.
func script(app App, body ...string) []string {
	out := []string{"osascript"}
	guarded := []string{body[0], `if not (application "` + string(app) + `" is running) then error "not running" number -600`}
	body = append(guarded, body[1:]...)
	for _, ln := range body {
		out = append(out, "-e", ln)
	}
	return out
}

// listScript prints one line per tab: "<tty>|<processing>".
func listScript(app App) []string {
	body := []string{`on run argv`, `set out to ""`}
	body = append(body, loopLines(app, []string{`set out to out & (tty of @S) & "|" & ` + procExpr(app) + ` & linefeed`})...)
	body = append(body, `return out`, `end run`)
	return script(app, body...)
}

// readScript prints "<matches>|<processing>" and then the tab's contents, for the tab whose tty is argv item 1.
func readScript(app App, tty string) []string {
	body := []string{`on run argv`, `set want to text 2 thru -1 of (item 1 of argv)`, `set n to 0`, `set body to ""`, `set proc to "-"`}
	body = append(body, loopLines(app, []string{
		`if (tty of @S) is want then`,
		`set n to n + 1`,
		`set body to (contents of @S) as text`,
		`set proc to ` + procExpr(app),
		`end if`,
	})...)
	body = append(body, `return (n as text) & "|" & proc & linefeed & body`, `end run`)
	return append(script(app, body...), "x"+tty)
}

// writeScript types text into the tab whose tty is argv item 1, only when exactly one tab has it (and, on iTerm2, it is
// not processing). Prints "wrote|1" or "refused|<matches>|<processing>". newline false is iTerm2 only.
func writeScript(app App, tty, text string, newline bool) []string {
	count := loopLines(app, []string{`if (tty of @S) is want then set n to n + 1`})
	var act []string
	if app == ITerm2 {
		nl := "yes"
		if !newline {
			nl = "no"
		}
		act = loopLines(app, []string{`if (tty of @S) is want then`, `tell @S to write text payload newline ` + nl, `end if`})
	} else {
		act = loopLines(app, []string{`if (tty of @S) is want then do script payload in @S`})
	}
	// iTerm2 only: whether the matched session is producing output now.
	busyLines := []string{}
	if app == ITerm2 {
		busyLines = loopLines(app, []string{`if (tty of @S) is want then set busy to (is processing of @S)`})
	}
	body := []string{`on run argv`, `set want to text 2 thru -1 of (item 1 of argv)`, `set payload to ""`, `if (length of (item 2 of argv)) > 1 then set payload to text 2 thru -1 of (item 2 of argv)`, `set n to 0`, `set busy to false`}
	body = append(body, count...)
	body = append(body, busyLines...)
	body = append(body, `if n is not 1 or busy then return "refused|" & (n as text) & "|" & (busy as text)`)
	body = append(body, act...)
	body = append(body, `return "wrote|1"`, `end run`)
	return append(script(app, body...), "x"+tty, "x"+text)
}

// ---- parsing ----

// Tab is one terminal tab as the app reports it.
type Tab struct {
	TTY        string
	Processing bool // iTerm2's `is processing`; always false for Terminal.app, which has no such property
}

func parseTabs(out string) []Tab {
	var tabs []Tab
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(ln)
		tty, proc, ok := strings.Cut(ln, "|")
		if !ok || !strings.HasPrefix(tty, "/dev/") {
			continue // a tab with no tty ("missing value") is skipped, not a failure of the whole list
		}
		tabs = append(tabs, Tab{TTY: tty, Processing: proc == "true"})
	}
	return tabs
}

// parseRead reads a readScript answer: the match count, the processing flag and the contents.
func parseRead(out string) (matches int, processing bool, contents string, ok bool) {
	head, body, _ := strings.Cut(out, "\n")
	ns, proc, found := strings.Cut(strings.TrimSpace(head), "|")
	if !found {
		return 0, false, "", false
	}
	n, err := strconv.Atoi(ns)
	if err != nil {
		return 0, false, "", false
	}
	return n, proc == "true", body, true
}

// screenOf builds the screen the readers judge from a tab's contents: the lines, without the blank rows below the box.
func screenOf(contents string) *orcaterm.Screen {
	lines := strings.Split(strings.ReplaceAll(contents, "\r", ""), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > screenRows {
		lines = lines[len(lines)-screenRows:]
	}
	return &orcaterm.Screen{Source: orcaterm.SourceScreen, Tail: append([]string{}, lines...)}
}

// screenRows is how many rows of the tab's contents the readers see: the visible screen's tail.
const screenRows = 60

// ---- handles ----

// HandlePrefix starts every handle this package makes; the Orca client's handles never do.
const HandlePrefix = "mac:"

// Handle names one agent terminal: the app, the tty and the agent's pid ("mac:Terminal:/dev/ttys005:4711").
type Handle struct {
	App App
	TTY string
	PID int
}

func (h Handle) String() string { return fmt.Sprintf("%s%s:%s:%d", HandlePrefix, h.App, h.TTY, h.PID) }

// ParseHandle reads a handle back. ok is false for anything this package did not make.
func ParseHandle(s string) (Handle, bool) {
	rest, ok := strings.CutPrefix(s, HandlePrefix)
	if !ok {
		return Handle{}, false
	}
	parts := strings.Split(rest, ":")
	if len(parts) != 3 || !strings.HasPrefix(parts[1], "/dev/tty") {
		return Handle{}, false
	}
	pid, err := strconv.Atoi(parts[2])
	if err != nil || pid <= 0 {
		return Handle{}, false
	}
	app := App(parts[0])
	if app != Terminal && app != ITerm2 {
		return Handle{}, false
	}
	return Handle{App: app, TTY: parts[1], PID: pid}, true
}
