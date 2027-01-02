package team

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/macterm"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// amalit-cli#4431 (stage A): a worker that runs in Terminal.app or iTerm2 on a Mac with no Orca resets itself through
// the terminal app's AppleScript interface (internal/macterm). The reset's own steps are the ones the Orca path takes:
// the same helper, the same checks before it types, the same hook signal for the recovery line. This file is only the
// finding of the terminal and the refusals that are this path's own.

// Refusal reasons of this path (codes, never text).
const (
	refusalGrantTerminal = "grant_missing_terminal"
	refusalGrantITerm2   = "grant_missing_iterm2"
	refusalAppNotRunning = "terminal_app_not_running"
	refusalAppUnreadable = "terminal_app_unreadable"
	refusalTTYNotUnique  = "tty_not_unique"
	// refusalOtherWorktree: the agent this process belongs to runs in another worktree than the one being reset, so the
	// helper would stop at its own look after the checkpoint was written.
	refusalOtherWorktree = "terminal_worktree_mismatch"
)

// The seams: a test stands in for the Mac.
var (
	macEnabled                = func() bool { return runtime.GOOS == "darwin" }
	macCensus  macterm.Census = macterm.ExecCensus{}
	macRunner                 = macterm.ExecRunner()
	macPID                    = os.Getpid
	macLogPath                = hostRunLogPath
	macPortFor                = defaultMacPort
)

// orcaClearTerminal is the Orca finder; a variable only so a test stands in for Orca.
var orcaClearTerminal = clearTerminalOrca

func defaultMacPort(app macterm.App) *macterm.Port {
	return &macterm.Port{App: app, Run: macRunner, Census: macCensus}
}

// SetMacSeamsForTest replaces the Mac seams and returns a restore func. TESTS ONLY, not goroutine-safe.
func SetMacSeamsForTest(enabled bool, census macterm.Census, run macterm.Runner, pid int, logPath string) func() {
	oe, oc, or_, op, ol, opf := macEnabled, macCensus, macRunner, macPID, macLogPath, macPortFor
	macEnabled = func() bool { return enabled }
	macCensus, macRunner, macPID = census, run, func() int { return pid }
	macLogPath = func() string { return logPath }
	macPortFor = defaultMacPort
	macGrantNoted.Lock()
	macGrantNoted.at = map[string]time.Time{}
	macGrantNoted.Unlock()
	macListNoted.Lock()
	macListNoted.at = map[string]time.Time{}
	macListNoted.Unlock()
	return func() { macEnabled, macCensus, macRunner, macPID, macLogPath, macPortFor = oe, oc, or_, op, ol, opf }
}

// hostRunLogPath is the host agent's log on a Mac (ai.amalit.host-run); "" when there is no home.
func hostRunLogPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "Library", "Logs", "amalit", "host-run.log")
}

// clearTerminal finds the terminal the clear is typed into, or says why there is none. Orca's terminal first (the #4422
// path, unchanged); only when there is none, and the agent runs in Terminal.app or iTerm2 on this Mac, the terminal app.
func clearTerminal(ctx context.Context, f *cmdutil.Factory, noCheck bool) (handle, reason, unmatched, where string) {
	handle, reason, unmatched, where = orcaClearTerminal(ctx, f, noCheck)
	if reason != refusalNoTerminal && reason != refusalOrca {
		return
	}
	if orcaHandle() != "" {
		return // Orca opened this terminal: its refusal stands
	}
	if h, r, u, w, tried := clearTerminalMac(ctx, noCheck); tried {
		return h, r, u, w
	}
	return
}

// clearTerminalMac reads, and writes nothing. tried is false when this path does not apply (not a Mac, or the agent does
// not run in Terminal.app or iTerm2), and the caller keeps its own refusal. The first Apple Event is a read, so a
// missing Automation grant refuses here, before any write (acceptance row 4).
func clearTerminalMac(ctx context.Context, noCheck bool) (handle, reason, unmatched, where string, tried bool) {
	if !macEnabled() {
		return "", "", "", "", false
	}
	procs, err := macCensus.Procs(ctx)
	if err != nil {
		return "", "", "", "", false
	}
	tg, ok := macterm.FindTarget(procs, macPID())
	if !ok {
		return "", "", "", "", false
	}
	port := macPortFor(tg.App)
	h := macterm.Handle{App: tg.App, TTY: tg.TTY, PID: tg.AgentPID}
	tabs, err := port.Tabs(ctx)
	switch {
	case errors.Is(err, macterm.ErrGrantMissing):
		return "", grantReason(tg.App), "", "", true
	case errors.Is(err, macterm.ErrNotRunning):
		return "", refusalAppNotRunning, "", "", true
	case err != nil:
		return "", refusalAppUnreadable, "", "", true
	}
	n := 0
	for _, t := range tabs {
		if t.TTY == tg.TTY {
			n++
		}
	}
	if n != 1 {
		return "", refusalTTYNotUnique, "", "", true // no tab, or more than one, has the agent's tty exactly
	}
	// Fail-open on purpose: where the worktree or the agents cannot be read this check says nothing, and the helper's own
	// look at the terminal (its directory against the worktree) still stops a mismatch before anything is typed.
	if wt, werr := clearWorktree(ctx); werr == nil {
		if agents, aerr := macCensus.Agents(ctx); aerr == nil {
			for _, a := range agents {
				if a.PID == tg.AgentPID && a.Cwd != "" && macterm.WorktreeRoot(a.Cwd) != macterm.WorktreeRoot(wt) {
					return "", refusalOtherWorktree, "", "", true
				}
			}
		}
	}
	if noCheck {
		return h.String(), "", "", "", true
	}
	sc := port.ReadScreen(ctx, h.String())
	if sc == nil {
		return "", refusalAppUnreadable, "", "", true
	}
	ident := tg.Family
	term := orcaterm.Terminal{Handle: h.String(), Connected: true, Writable: true, AgentIdentity: &ident}
	family, r := orcaterm.ReadForReset(term, sc, time.Now())
	switch r {
	case orcaterm.ResetReady:
		return h.String(), "", "", "", true
	case orcaterm.ResetDraft:
		return "", refusalDraft, "", "", true
	case orcaterm.ResetMenu:
		return "", refusalMenu, "", "", true
	case orcaterm.ResetUnrecognized:
		return "", string(r), orcaterm.UnmatchedLine(sc.Tail, family), orcaterm.UnmatchedWhere(sc.Tail, family), true
	}
	return "", codeOrUnknown(string(r)), "", "", true
}

func grantReason(app macterm.App) string {
	if app == macterm.ITerm2 {
		return refusalGrantITerm2
	}
	return refusalGrantTerminal
}

func grantApp(reason string) string {
	if reason == refusalGrantITerm2 {
		return "iTerm2"
	}
	return "Terminal"
}

// isGrantRefusal says a refusal is the missing Automation grant.
func isGrantRefusal(reason string) bool {
	return reason == refusalGrantTerminal || reason == refusalGrantITerm2
}

// grantSetupStep is the one-time step a missing grant needs, named in the refusal.
func grantSetupStep(app string) string {
	return fmt.Sprintf("System Settings > Privacy & Security > Automation: allow the entry macOS lists for amalit (expected to be the terminal app that runs it) to control %s (a person at the Mac does this once)", app)
}

// logGrantRefusal appends one line to the host agent's log, so the host's owner sees it where the host's own output
// goes (~/Library/Logs/amalit/host-run.log). Codes only. A log that cannot be written changes nothing: the command's own
// refusal and the reset log carry the same facts.
func logGrantRefusal(reason string, now time.Time) {
	logGrantLine(reason, "reset-context refused", now)
}

// logGrantLine is one line of the host log: what was refused (op), the code and the setup step.
func logGrantLine(reason, op string, now time.Time) {
	path := macLogPath()
	if path == "" || !isGrantRefusal(reason) {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	fh, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) // #nosec G304 -- the host agent's own log
	if err != nil {
		return
	}
	defer func() { _ = fh.Close() }()
	_ = fh.Chmod(0o600) // whatever the umask or an older file's mode: the log is the owner's
	_, _ = fmt.Fprintf(fh, "%s %s (%s): code %s; nothing was typed. Setup: %s\n", now.UTC().Format(time.RFC3339), op, reason, macterm.GrantCode, grantSetupStep(grantApp(reason)))
}

// macClientFor is the typing surface for a request's handle: the terminal app's port for a handle this package made, else
// nil (the caller uses Orca).
func macClientFor(handle string) orca.Terminals {
	h, ok := macterm.ParseHandle(handle)
	if !ok {
		return nil
	}
	return macPortFor(h.App)
}

// macGrantProblem is the helper's check before its first write: a port whose app refuses the read (-1743) writes nothing.
func macGrantProblem(ctx context.Context, handle string) string {
	h, ok := macterm.ParseHandle(handle)
	if !ok {
		return ""
	}
	if err := macPortFor(h.App).CheckGrant(ctx); errors.Is(err, macterm.ErrGrantMissing) {
		return grantReason(h.App)
	}
	return ""
}

// macGrantNoteEvery is how often a host notes a missing grant in its log: a host lists terminals every cycle.
const macGrantNoteEvery = 10 * time.Minute

var macGrantNoted = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// noteMacGrantMissing appends one line to the host agent's log per app per macGrantNoteEvery.
func noteMacGrantMissing(app macterm.App, now time.Time) {
	macGrantNoted.Lock()
	last, seen := macGrantNoted.at[string(app)]
	due := !seen || now.Sub(last) >= macGrantNoteEvery
	if due {
		macGrantNoted.at[string(app)] = now
	}
	macGrantNoted.Unlock()
	if due {
		logGrantLine(grantReason(app), "wake delivery to a terminal app refused", now)
	}
}

// deliveryTerminals is the surface delivery types through: Orca's client, and on a Mac also the agent tabs of Terminal.app
// and iTerm2 (cli#4431: a wake reaches a plain-terminal agent by the same adapter and grant as the reset). Off a Mac it is
// the Orca client alone, as it was.
func deliveryTerminals(orcaClient macterm.Surface, orcaBin string, book *delivery.StatusBook) macterm.Surface {
	if !macEnabled() {
		return orcaClient
	}
	u := &macterm.Union{Orca: orcaClient, OnFail: func(app macterm.App, _ error) {
		if app == "Orca" && macOrcaAbsent(orcaBin) {
			return // no Orca here: its not answering is the normal case on a plain Mac, not a failure to report
		}
		noteMacListFailed(app, time.Now())
	}, OnApp: func(app macterm.App, missing bool) {
		// The host's status record (`team host status`) says which app refused and the setup step; the host agent's log
		// gets one line per app per ten minutes.
		if book != nil {
			book.Automation(string(app), macterm.GrantCode, missing, time.Now())
		}
		if missing {
			noteMacGrantMissing(app, time.Now())
		}
	}}
	for _, app := range macterm.Apps {
		u.Ports = append(u.Ports, macPortFor(app))
	}
	return u
}

// knownMacApp is app when it is one of the terminal apps this host drives, else "withheld": a status file is a local
// record a person may have edited, and nothing it holds is printed unchecked.
func knownMacApp(app string) string {
	for _, a := range macterm.Apps {
		if string(a) == app {
			return app
		}
	}
	return "withheld"
}

// knownGrantCode is the code a status file may carry: the one this path records, else "withheld". The file is a local
// record a person may have edited; nothing in it is printed unchecked.
func knownGrantCode(code string) string {
	if code == macterm.GrantCode {
		return code
	}
	return "withheld"
}

var macListNoted = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// noteMacListFailed puts one line per app per ten minutes in the host log: the app's tabs are missing from the delivery
// list for a reason other than the grant (a timeout, a script error), so its agents look like they have no terminal.
func noteMacListFailed(app macterm.App, now time.Time) {
	macListNoted.Lock()
	last, seen := macListNoted.at[string(app)]
	due := !seen || now.Sub(last) >= macGrantNoteEvery
	if due {
		macListNoted.at[string(app)] = now
	}
	macListNoted.Unlock()
	path := macLogPath()
	if !due || path == "" || (app != "Orca" && knownMacApp(string(app)) == "withheld") {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	fh, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) // #nosec G304 -- the host agent's own log
	if err != nil {
		return
	}
	defer func() { _ = fh.Close() }()
	_ = fh.Chmod(0o600)
	what := "the tabs of " + string(app) + " could not be listed (timeout or script error)"
	if app == "Orca" {
		what = "Orca's terminal list did not answer (installed but not running, or failing)"
	}
	_, _ = fmt.Fprintf(fh, "%s wake delivery: %s; its workers are missing from this cycle's list and are retried the next\n", now.UTC().Format(time.RFC3339), what)
}

// macOrcaAbsent says Orca is not installed on this host: the configured binary (else "orca" on the PATH) is not there.
var macOrcaAbsent = func(bin string) bool {
	if bin == "" {
		bin = "orca"
	}
	if strings.Contains(bin, "/") {
		_, err := os.Stat(bin)
		return err != nil
	}
	_, err := exec.LookPath(bin)
	return err != nil
}
