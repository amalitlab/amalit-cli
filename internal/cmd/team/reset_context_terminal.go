package team

import (
	"context"
	"fmt"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/macterm"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

// hadron-cli#6368: a worker's own reset refuses while a person is typing into its terminal. "A person is attached"
// is not inferred from anything stored: the signal is what the terminal shows at the moment of the reset, read the
// way `amalit orca terminal input` reads it. Advice computed on demand, never a platform fact.
//
// A worker runs this command mid-turn, so its screen is always busy: busy is never a refusal here (that is
// `orca terminal context reset`'s gate, for a host typing from outside). Only the prompt box counts.
//
// LIMITS, stated in the command help: Claude Code draws a message queued behind the turn as a hint in the prompt
// box ("Press up to edit queued messages", seen by QA), which reads as a draft and refuses, on purpose
// (orcaterm.ShowsQueuedHint, pinned in cli#3976); other agents are not known to. A person present but silent is not detectable.

const (
	refusalDraft       = "draft"
	refusalMenu        = "menu_or_question"
	refusalNoTerminal  = "no_terminal"
	refusalOrca        = "orca_unreachable"
	refusalProbe       = "probe_failed"
	refusalNoBinding   = "no_binding"
	refusalUnsupported = "clear_unsupported"
)

// readOwnInput reads the prompt box of this worker's terminal. A variable only so a test can stand in for Orca.
var readOwnInput = orca.ReadWorkerResetInput

// SetOwnInputReaderForTest replaces the terminal read and returns a restore func. TESTS ONLY, not goroutine-safe.
func SetOwnInputReaderForTest(fn func(ctx context.Context, f *cmdutil.Factory, workerID, appID string) (tp.InputResult, error)) func() {
	old := readOwnInput
	readOwnInput = fn
	return func() { readOwnInput = old }
}

// clearTerminalOrca finds the Orca terminal the clear is typed into, or says why there is none. It reads, and writes nothing.
//
// The terminal is the one Orca opened this agent in (ORCA_TERMINAL_HANDLE) when the environment carries it, else
// the one terminal the worker's binding has on this host. How the agent was launched (a host with a pid, a host
// relaunch without one, a hand start in a pane) is no part of the answer: only whether a terminal can be typed into.
// noCheck skips the judgement of the prompt box (a draft, a menu), never the finding of the terminal.
func clearTerminalOrca(ctx context.Context, f *cmdutil.Factory, noCheck bool) (handle, reason, unmatched, where string) {
	if !clearSupported {
		return "", refusalUnsupported, "", ""
	}
	env := orcaHandle()
	if noCheck && env != "" {
		return env, "", "", ""
	}
	b, _, err := readBindingFile(ctx)
	if err != nil || b == nil || b.WorkerID == "" {
		return "", refusalNoBinding, "", ""
	}
	target := env
	if target == "" {
		target = b.WorkerID
	}
	res, err := readOwnInput(ctx, f, target, b.AppID)
	if err != nil {
		switch exitcode.FromError(err) {
		case exitcode.NotFound:
			return "", refusalNoTerminal, "", ""
		case exitcode.OrcaUnreachable:
			return "", refusalOrca, "", ""
		}
		return "", refusalProbe, "", ""
	}
	if !noCheck {
		switch res.Input {
		case tp.InputEmpty:
		case tp.InputDraft:
			return "", refusalDraft, "", ""
		case tp.InputMenu:
			return "", refusalMenu, "", ""
		default:
			if res.Reason != nil && *res.Reason != "" {
				// The reason is the probe's, and the log's "no screen text" promise rests on this check (cli#4670): one
				// source for the log and the refusal message.
				return "", codeOrUnknown(string(*res.Reason)), res.Unmatched, res.UnmatchedWhere
			}
			return "", string(tp.Unrecognized), res.Unmatched, res.UnmatchedWhere // an unknown screen with no (or an empty) reason still refuses
		}
	}
	if env != "" {
		return env, "", "", ""
	}
	if res.Terminal == nil || *res.Terminal == "" {
		return "", refusalNoTerminal, "", ""
	}
	return *res.Terminal, "", "", ""
}

// logRefusal writes the refusal's log entry before anything else is written (cli#4577): step check, its reason, and
// the screen line the check could not match kept apart. Without a readable binding there is nowhere to write it.
func logRefusal(ctx context.Context, reason, unmatched string, now time.Time) {
	loc, err := locateBinding(ctx, false)
	if err != nil {
		return
	}
	worker, session := "", ""
	if b, _, berr := readBindingFile(ctx); berr == nil && b != nil {
		worker, session = b.WorkerName, b.SessionID
	}
	e := newResetLogEntry(now.UTC(), worker, session, "", "", thisAgent())
	e.Step, e.Outcome, e.Reason, e.FinishedAt = stepCheck, logRefused, reason, now.UTC()
	_ = appendResetLog(loc, e, unmatched, now) // a record, not the refusal: the refusal stands either way
}

// refuseResetContext is the refusal as an error: exit 5, with the reason and the way past it.
func refuseResetContext(reason string) error { return refuseResetContextAt(reason, "") }

// refuseResetContextAt is the refusal with the place of the screen line the check could not read (orcaterm.UnmatchedWhere): a
// code, a row and a length, never the line's text (cli#4786). Only an unreadable screen (unrecognized) carries it.
func refuseResetContextAt(reason, where string) error {
	hint := "Wait, or ask the person; pass --no-terminal-check only when sure nobody is there"
	switch reason {
	case refusalNoTerminal, refusalUnsupported, refusalNoBinding:
		hint = "The reset types /clear into this agent's own Orca terminal, and none can be found: run `amalit team session shed` and clear by hand"
	case refusalOrca:
		hint = "Start or reach Orca and retry, or run `amalit team session shed` and clear by hand"
	case refusalGrantTerminal, refusalGrantITerm2:
		hint = "One-time setup: " + grantSetupStep(grantApp(reason)) + ". Until then run `amalit team session shed` and clear by hand"
	case refusalAppNotRunning, refusalAppUnreadable, refusalTTYNotUnique, refusalOtherWorktree:
		hint = "Run `amalit team session shed` and clear by hand"
	}
	place := ""
	if where != "" && reason == string(tp.Unrecognized) {
		place = " The line it could not read: " + where + " (its text is not printed)."
	}
	return exitcode.Newf(exitcode.Conflict, "reset-context refused (%s): this worker's terminal %s.%s Nothing was written but the reset log's line, and nothing was ended. %s", reason, refusalWhy(reason), place, hint)
}

func refusalWhy(reason string) string {
	switch reason {
	case refusalDraft:
		return "has text typed into its prompt box that a reset would throw away"
	case refusalMenu:
		return "has a menu or question open"
	case refusalNoTerminal:
		return "was not found on this host, so its screen cannot be read"
	case refusalOrca:
		return "cannot be read: Orca did not answer"
	case refusalUnsupported:
		return "cannot be typed into on this platform (the reset types the agent's clear command through Orca)"
	case refusalNoBinding:
		return "has no readable session binding, so its terminal cannot be looked up"
	case "plan_mode":
		return "is in plan mode, where a reset is not typed"
	case refusalGrantTerminal, refusalGrantITerm2:
		return "cannot be typed into: macOS Automation is not authorized for " + grantApp(reason) + " (" + macterm.GrantCode + ")"
	case refusalAppNotRunning:
		return "runs in a terminal app that is not answering as running"
	case refusalAppUnreadable:
		return "cannot be read through its terminal app"
	case refusalTTYNotUnique:
		return "is not the only tab of its terminal app with this tty, so which tab to clear cannot be told"
	case refusalOtherWorktree:
		return "runs in another worktree than the one being reset, so its terminal cannot be matched"
	case "multiple_terminals":
		return "is not the only agent terminal in this worktree, so which one to clear cannot be told"
	}
	return fmt.Sprintf("could not be read (%s)", reason)
}
