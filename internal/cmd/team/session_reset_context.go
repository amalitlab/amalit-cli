package team

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// hadron-cli#2161 (C12): `team session reset-context` is a context reset that
// relaunches at once (Holger, #109643; the name, #109658). It writes the
// checkpoint and the resume claim exactly as `shed` does, under checkpoints:,
// then leaves a relaunch stamp beside the binding and ends its own agent. The
// host's poller sees that agent exit and relaunches the worker through C5's
// Runner; the stamp only ever makes a relaunch C5 would make happen sooner.

// AgentPIDEnv is the agent's own pid, exported by the Orca launch.
const AgentPIDEnv = delivery.AgentPIDEnv

const (
	relaunchPending = "pending"
	relaunchFailed  = "failed"
	relaunchNone    = "none"

	// agentSignalPending: the agent's pid is proven and pinned, and SIGTERM is
	// sent after this receipt. The receipt cannot report the signal's own
	// result (the agent it goes to is the one that reads it); a signal that
	// still fails says so on stderr (Jibril's delta P2).
	agentSignalPending = "signal-pending"
	// agentEnded is endOwnAgent's word for a signal that was delivered.
	agentEnded   = "signalled"
	agentExitNow = "exit-now"
	agentNone    = "none"

	promptFileWritten = "written"
	promptFileFailed  = "failed"
	promptFileNone    = "none"
)

// resetContextDTO is the stable --json shape of `session reset-context`.
type resetContextDTO struct {
	Status   string  `json:"status"`
	Node     *string `json:"node"`
	Claim    string  `json:"claim"`
	Relaunch string  `json:"relaunch"`
	Exit     string  `json:"exit"`
	Reason   *string `json:"reason"`
	// Handover is the checkpoint hand-over, as `session shed` reports it (hadron-cli#3341 item 6).
	Handover string `json:"handover"`
	// PromptFile is the exit helper's recovery prompt file (hadron-cli#3346 D2): "written", "failed" (the helper
	// is given --checkpoint only) or "none" when no helper consumes one.
	PromptFile string `json:"promptFile"`
	// Prompt is set only by --print-prompt.
	Prompt *string `json:"prompt,omitempty"`
}

// recoveryPromptFile is the rendered recovery prompt, beside the binding, that the exit helper is given
// (hadron-cli#3341 item 7): a host stages the CLI's text and carries no copy of its own.
const recoveryPromptFile = "hadron-team-recovery-prompt.md"

func newCmdSessionResetContext(f *cmdutil.Factory) *cobra.Command {
	o := &shedOptions{resetContext: true}
	var noTerminalCheck, clearHelper, showStatus bool
	cmd := &cobra.Command{
		Use:   "reset-context [--note-file <path>] [--transcript <path>] [--print-prompt] [--authored-with <task> --authored-revision <n> | --authored-with none --authored-reason <text>]",
		Short: "Reset your context: checkpoint, then end this agent for a host relaunch, or clear it in place",
		Long: `Reset this worktree's worker context and come back at once, in the same
session. In order:

  1. the checkpoint node, ` + "`checkpoints:<YYYY-MM-DD-HHMMSS>`" + ` (UTC) in the worker's
     own memory, read back, exactly as ` + "`session shed`" + ` writes its node
     (the note and the transcript tail only, --note-file and --transcript).
     Write a note only when something is in flight that the platform does not
     show; without --note-file the node says so and the recovery prompt names
     no checkpoint;
  2. the resume claim, last of the server writes;
Then one of two paths, by who started this agent:

  A host-launched agent (the pid proof below holds, or a host exit helper is
  configured), as before:
  3. a relaunch stamp beside the session binding, naming this worker,
     session and checkpoint;
  4. the end of this agent: SIGTERM to exactly the pid the host's Orca launch
     exported as ` + AgentPIDEnv + `, and only while that pid is an
     ancestor of this command. Never a pattern, never another process.

  An agent no host launched (a chat you started by hand, on a Mac or a Linux
  developer machine) in an Orca terminal (` + OrcaTerminalHandleEnv + ` is set):
  3. no stamp, and nothing is ended or signalled. The receipt says
     "exit":"clear-pending" and "relaunch":"none", and a detached helper
     starts after it. END YOUR TURN NOW and run nothing more: the helper
     waits until this terminal is idle at an EMPTY prompt (not merely idle:
     text in the box is never typed over), checks again on a fresh read of
     the same terminal and process, types the agent's own clear command
     (/clear for Claude Code, /new for Codex), waits again, and types one
     line that runs ` + "`session boot-prompt`" + `, then ` + "`session take-checkpoint`" + `. A dialog
     (a trust prompt, a menu) is never typed into. It gives up after 15
     minutes. What became of it: ` + "`session reset-context --status`" + `.

The host (team host run) sees the agent it launched exit, finds the fresh stamp for
the same session, and starts a new agent in the same worktree through the
same launcher, guards and hourly cap as its periodic relaunch. The new
agent follows the recovery prompt: its boot prompt first
(` + "`session boot-prompt`" + `), then ` + "`session recover`" + `, then the checkpoint, when one
is named, as a status note only.

Nobody typing: before anything is written, a host-run worker
(the pid proof of step 4 holds) has its own prompt box read, as
` + "`amalit orca terminal input`" + ` reads it. Text in the box refuses (reason draft), an
open menu or question refuses (menu_or_question), and so does a screen that
cannot be read: any unknown reason of that command, no_terminal (this worker has
no terminal on the host), orca_unreachable, no_binding (the binding cannot be read) or probe_failed (the read failed some other way). A refusal exits 5 with nothing
written and nothing ended; wait, or ask the person. --no-terminal-check skips
only this read, never the pid proof; use it only when sure nobody is there. A
busy screen with an empty box is the ordinary self-reset and goes ahead. Limits:
Claude Code draws a queued message as a hint in the box, which reads as a draft and
refuses, so a queued message is covered there (other agents are not known to);
a person present but silent is not detectable; and on the exit-helper path no agent
is pinned, so no check is made. The box is read once, before anything is written:
text typed after that read, before the agent ends, is not seen (the clear path's
helper checks the box again before it types). The clear path reads the same box and refuses the
same way, and --no-terminal-check skips only that read.

--print-prompt  print the recovery prompt this reset would hand on, and nothing
          else: no node, no claim, no stamp, no signal, no helper. The note file
          is not read; given --note-file, the prompt names
          ` + "`session take-checkpoint`" + `, which a reset at this moment would register.
If anything does not line up (no stamp, another session, a refusal, the cap,
the host is not running), nothing is started early and the host's ordinary relaunch sweep
brings the worker back. A failed checkpoint writes no stamp and ends nothing.

--json prints {"status":"written|failed","node","claim":"written|failed|none",
"relaunch":"pending|failed|none","exit":"signal-pending|helper-pending|clear-pending|exit-now|none","reason",
"handover":"registered|cleared|failed|none","promptFile":"written|failed|none"}.
handover is the checkpoint hand-over:
registered (the node is registered for ` + "`session take-checkpoint`" + `), cleared (no
note or transcript, or a reset that failed: an explicit none is registered),
failed (the registration was refused or lost twice, or a failed reset could not
send its clear; the recovery prompt then
names the node inline when there is one, else says none, and has the next
context run ` + "`session take-checkpoint --discard`" + ` once), none (nothing was
registered). "promptFile":"written|failed|none" is the exit helper's prompt
file (below): "none" when no helper is run.
"signal-pending" is NOT success: it means the CLI signals next, and the
outcome is not in this receipt. The agent's pid is proven and pinned, and
SIGTERM goes to it right after this receipt is written. A receipt that
cannot be written signals nothing. A signal that still fails says so on
stderr ("exit it now").
"clear-pending" is NOT success either, and READ STDERR before you end your turn: a helper that could not start says so there ("type /clear yourself"), while this receipt still says clear-pending. The checkpoint and claim are written, no stamp is,
nothing is ended, and a detached helper clears this conversation after this
receipt (above). The helper's outcome is the record
hadron-team-reset-status.json beside the session binding (mode 0600; version 1;
outcome cleared, blocked_dialog, clear_not_started, trigger_not_started,
terminal_mismatch, timeout, draft or helper_not_started; the checkpoint and,
when Orca refused a send, its error code; no screen or prompt text), which
--status reads: ` + "`session reset-context --status [--json]`" + ` prints
{"outcome":"none|pending|<an outcome above>","sessionId","checkpoint","startedAt",
"finishedAt","orcaCode"} and writes and sends nothing ("pending": the helper
runs, or died; it never outlives 15 minutes). A receipt that cannot be written
starts no helper, and a helper that cannot start is said on stderr: type /clear
yourself, then run ` + "`session boot-prompt`" + `. This path is not built for Windows.
"helper-pending" is NOT success either: this host names an exit helper (below),
it was validated, and it is run right after this receipt. Then end your turn now
and run nothing more: the helper ends this AGENT once it is idle, never the
session: the binding and the session stay, and the host relaunches the agent.
A receipt that cannot be written runs no helper (stderr says so), and a helper
that fails or times out after the receipt is said on stderr: exit your agent
yourself.
"exit-now": nothing will be signalled, because this agent was not launched
through Orca by the host or its pid could not be proven, and no exit helper
ran (none is configured, or "reason" says why the configured one was refused).
Exit your agent yourself within two minutes.

Exit helper (host configuration, only on the "exit-now" branch, after the
checkpoint and the relaunch stamp are written): the file ` + exitHelperFile + ` in the
Hadron config directory ($XDG_CONFIG_HOME/amalit, default ~/.config/amalit)
holds one absolute path. It is never read from a
repository, a binding or the server. The file and the helper must be regular
files you own that group and others cannot write; a symlink is refused. The
helper is run without a shell as "<helper> --checkpoint <node URN>
--prompt-file <path>" with a bounded timeout, its output discarded and never
echoed. The prompt file holds the rendered recovery prompt, the text
--print-prompt prints, mode 0600 beside the session binding: stage that text
for the relaunched agent rather than a copy of your own. The previous reset's
file is removed first, so a write that fails leaves no file at that path. A
prompt file that cannot be written is said on stderr and in
"promptFile":"failed", and the helper is run with --checkpoint only, never
given a path. When the binding's directory cannot be locked or the old file
cannot be removed, that old file can remain, unnamed. It must return
promptly (fork a watcher and return; never wait for this command to exit) and
end the agent only after this command has returned and the agent is idle.
Every directory above the helper, up to the root, must be owned by you or root
and not writable by group or others (a sticky directory is allowed), even above
a directory only you can enter. A symlink on the way is followed, must be
yours or root's, and the directory holding it is checked too. All of this is
checked again just before the helper runs. A refused helper is not run:
"exit-now" with the reason.
Exit 0 unless the command line is wrong (exit 2) or the reset is refused (exit 5).

--status  print what became of the last clear-based reset, and nothing else.`,
		Example: `  # reset with your own narrative carried into the checkpoint
  amalit team session reset-context --note-file reset-notes.md --json`,
		Args: func(cmd *cobra.Command, args []string) error {
			err := cobra.NoArgs(cmd, args)
			if err != nil {
				noTerminalCheck = false // a refused argument list is a way out too: the override never outlives it
			}
			return err
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			defer func() { noTerminalCheck = false }()                // the override is for this run only, never a reused instance's next
			defer func() { clearHelper, showStatus = false, false }() // likewise for the two modes: one run, one mode
			if clearHelper {
				return runClearHelper(cmd.Context(), f)
			}
			if showStatus {
				return printResetStatus(cmd.Context(), f)
			}
			o.transcriptEmpty = cmd.Flags().Changed("transcript") && strings.TrimSpace(o.transcript) == ""
			if o.transcriptEmpty {
				return exitcode.Newf(exitcode.Usage, "--transcript names a file but was empty (an unset variable?); omit it for no transcript tail")
			}
			claim, fromTaskUse, err := checkpointClaim(cmd.Context(), f, cmd.Flags())
			if err != nil {
				return err
			}
			o.claim, o.claimFromTaskUse = claim, fromTaskUse
			o.noteFileSet = cmd.Flags().Changed("note-file")
			o.now = time.Now
			if o.printPrompt {
				return printResetPrompt(cmd.Context(), f, *o)
			}
			if o.noteFileSet {
				text, refusal := shedNotesOf(o.noteFile)
				if refusal != "" {
					return exitcode.Newf(exitcode.Usage, "%s", refusal)
				}
				o.notes, o.notesRead = text, true
			}
			// One pin decides both the terminal check and the end (hadron-cli#6368): a transient failure of a
			// second pin can neither skip the check nor, later, succeed and signal an unchecked agent.
			o.pin = nil // a reused command instance never carries an earlier run's (closed) pin
			if pin, ok := pinOwn(os.Getenv(AgentPIDEnv)); ok {
				o.pin = pin
				if !noTerminalCheck {
					if reason := terminalRefusal(cmd.Context(), f, true); reason != "" {
						pin.close()
						return refuseResetContext(reason)
					}
				}
			}
			// No pin and no configured exit helper: a hand-started chat in an Orca terminal resets by clearing it
			// (hadron-cli#4142). The same terminal check runs first, and the override is the same flag.
			o.clearHandle = ""
			if o.pin == nil && clearSupported {
				if handle := orcaHandle(); handle != "" {
					if _, _, _, configured := lookupExitHelper(); !configured {
						if !noTerminalCheck {
							if reason := terminalRefusal(cmd.Context(), f, true); reason != "" {
								return refuseResetContext(reason)
							}
						}
						o.clearHandle = handle
					}
				}
			}
			return runResetContext(cmd.Context(), f, *o)
		},
	}
	cmd.SetHelpFunc(func(c *cobra.Command, args []string) {
		noTerminalCheck = false // a successful --help is a way out too: the override never outlives it
		if p := c.Parent(); p != nil {
			p.HelpFunc()(c, args)
		}
	})
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		noTerminalCheck = false // a flag that fails to parse is a way out too: the override never outlives it
		return err
	})
	fl := cmd.Flags()
	fl.BoolVar(&noTerminalCheck, "no-terminal-check", false, "skip the check that nobody is typing in this worker's terminal (use only when sure nobody is there)")
	fl.StringVar(&o.transcript, "transcript", "", "append the tail of this host transcript file to the node (opt-in; NOT scrubbed)")
	fl.StringVar(&o.noteFile, "note-file", "", "append this file's text (UTF-8, 64 KiB at most) to the node as ## Notes (NOT scrubbed)")
	fl.BoolVar(&clearHelper, "clear-helper", false, "run the detached clear helper (started by this command; not for people)")
	_ = fl.MarkHidden("clear-helper")
	fl.BoolVar(&showStatus, "status", false, "print what became of the last clear-based reset (cleared, pending, blocked_dialog, ...) and nothing else")
	fl.BoolVar(&o.printPrompt, "print-prompt", false, "print the recovery prompt only: no node, no claim, no stamp, nothing ended")
	return cmd
}

// pinOwn is pinOwnAgent; a variable only so a test can count the calls and fail one (SetPinOwnForTest).
var pinOwn = pinOwnAgent

// SetPinFailsFirstForTest makes the first pin fail and every later one succeed as it really would; it returns the
// number of pins asked for and a restore func. TESTS ONLY, not goroutine-safe.
func SetPinFailsFirstForTest() (*int, func()) {
	old, calls := pinOwn, 0
	pinOwn = func(v string) (ownAgent, bool) {
		calls++
		if calls == 1 {
			return nil, false
		}
		return old(v)
	}
	return &calls, func() { pinOwn = old }
}

// printResetPrompt is reset-context --print-prompt: the prompt runShed would render, with nothing written.
func printResetPrompt(ctx context.Context, f *cmdutil.Factory, o shedOptions) error {
	p := runShed(ctx, f, o).dto
	d := resetContextDTO{Status: p.Status, Node: p.Node, Claim: p.Claim, Relaunch: relaunchNone, Exit: agentNone, Reason: p.Reason, Handover: p.Handover, PromptFile: promptFileNone, Prompt: p.Prompt}
	if d.Reason != nil && d.Status == shedFailed {
		_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "amalit: team session reset-context: %s\n", *d.Reason)
	}
	return output.Write(f.IOStreams, f.JSON, d, func(w io.Writer) error {
		if d.Prompt == nil {
			return nil
		}
		_, e := fmt.Fprint(w, *d.Prompt)
		return e
	})
}

func runResetContext(ctx context.Context, f *cmdutil.Factory, o shedOptions) error {
	shed := runShed(ctx, f, o)
	out := shed.dto
	d := resetContextDTO{Status: out.Status, Node: out.Node, Claim: out.Claim, Relaunch: relaunchNone, Exit: agentNone, Reason: out.Reason, Handover: out.Handover, PromptFile: promptFileNone}
	clearing := o.clearHandle != "" && out.Status == shedWritten && out.Node != nil
	if clearing {
		// A clear ends nothing and asks no host to relaunch: no stamp (it would ask a Linux host to relaunch an agent
		// that never exits).
		d.Exit = agentClearPending
	} else if out.Status == shedWritten && out.Node != nil {
		if err := writeRelaunchStamp(ctx, *out.Node, o.now()); err != nil {
			// No stamp: nothing is ended, so the agent does not wait on a
			// relaunch that will not come early.
			d.Relaunch = relaunchFailed
			reason := "the relaunch stamp could not be written; nothing was ended"
			d.Reason = &reason
		} else {
			d.Relaunch = relaunchPending
		}
	}
	if line := stderrLine(d.Reason != nil && (d.Status == shedFailed || d.Claim == shedClaimFailed || d.Relaunch == relaunchFailed), d.Reason, d.Handover); line != "" {
		_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "amalit: team session reset-context: %s\n", line)
	}
	var agent ownAgent
	if d.Relaunch == relaunchPending {
		d.Exit = agentExitNow
		if o.pin != nil {
			agent, d.Exit = o.pin, agentSignalPending
		} else if path, validated, refusal, configured := lookupExitHelper(); configured {
			// cli#3299: only on this branch, only after the checkpoint and the stamp are written. A refused
			// helper is not run and the receipt says exit-now with the reason; a validated one is run after
			// the receipt, as the signal is.
			if refusal != "" {
				reason := exitHelperRefusal(refusal)
				d.Reason = &reason
			} else {
				reason := helperPendingReason
				promptFile, perr := writeRecoveryPromptFile(ctx, shed.recovery)
				if perr != nil {
					d.PromptFile = promptFileFailed
					_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "amalit: team session reset-context: the recovery prompt file could not be written (%v); the exit helper is given the checkpoint only\n", perr)
				} else {
					d.PromptFile = promptFileWritten
				}
				agent, d.Exit, d.Reason = exitHelper{path: path, checkpoint: *out.Node, promptFile: promptFile, validated: validated}, agentHelperPending, &reason
			}
		}
	}
	if agent == nil && o.pin != nil {
		o.pin.close() // pinned but not used (no relaunch, or no end): never leak the handle
	}
	var receiptErr error
	finishResetContext(f.IOStreams.ErrOut, agent, func() error {
		receiptErr = output.Write(f.IOStreams, f.JSON, d, func(w io.Writer) error {
			if d.Status == shedFailed {
				return nil
			}
			node := ""
			if d.Node != nil {
				node = *d.Node
			}
			_, e := fmt.Fprintf(w, "✓ context reset %s: %s (claim: %s, relaunch: %s)\n", d.Status, node, d.Claim, d.Relaunch)
			if e == nil && d.Exit == agentExitNow {
				_, e = fmt.Fprintln(w, "This agent could not be ended by its own pid (not launched by the host through Orca, or its pid could not be proven): exit it now; the host relaunches the worker.")
				if e == nil && d.Reason != nil {
					_, e = fmt.Fprintln(w, *d.Reason)
				}
			}
			if e == nil && d.Exit == agentHelperPending {
				_, e = fmt.Fprintln(w, *d.Reason)
			}
			if e == nil && d.Exit == agentClearPending {
				_, e = fmt.Fprintln(w, clearPendingText)
			}
			return e
		})
		return receiptErr
	})
	if clearing {
		startClear(ctx, f, o, d, receiptErr)
	}
	return nil
}

// ownAgent is this command's agent, pinned and proven, ready to signal.
type ownAgent interface {
	signal() error
	close()
}

// finishResetContext writes the receipt FIRST, while the agent still reads
// it, and only then signals the pinned agent (Jibril's delta P2s). Every
// refusal came before, in the pin. A receipt that could not be written
// signals nothing: the agent has not been told, so it is not ended. A signal
// that still fails (the process already gone) is said on stderr: exit now.
// The pinned handle is closed on every path.
func finishResetContext(errOut io.Writer, agent ownAgent, receipt func() error) {
	err := receipt()
	if agent == nil {
		return
	}
	defer agent.close()
	receiptFailed := "amalit: team session reset-context: the receipt could not be written, so nothing was signalled: exit your agent yourself; the host relaunches the worker."
	signalFailed := "amalit: team session reset-context: the signal to this agent failed after the receipt: exit it now; the host relaunches the worker."
	if n, ok := agent.(interface{ receiptFailed() string }); ok {
		receiptFailed = n.receiptFailed()
	}
	if n, ok := agent.(interface{ signalFailed() string }); ok {
		signalFailed = n.signalFailed()
	}
	if err != nil {
		_, _ = fmt.Fprintln(errOut, receiptFailed)
		return
	}
	if agent.signal() != nil {
		_, _ = fmt.Fprintln(errOut, signalFailed)
	}
}

// writeRecoveryPromptAtomic is the prompt file's write. A variable only so a test can make it fail
// (SetRecoveryPromptWriteFailForTest). TESTS ONLY and not goroutine-safe: the setter swaps a package-level
// variable, so a test that uses it must not run in parallel (hadron-cli#3366 E4).
var writeRecoveryPromptAtomic = func(h cacheHandle, data []byte) error {
	return h.writeAtomic(recoveryPromptFile, data)
}

// SetRecoveryPromptWriteFailForTest makes the prompt file's write fail, without writing, and returns a restore func.
func SetRecoveryPromptWriteFailForTest() func() {
	old := writeRecoveryPromptAtomic
	writeRecoveryPromptAtomic = func(cacheHandle, []byte) error { return fmt.Errorf("injected write failure") }
	return func() { writeRecoveryPromptAtomic = old }
}

// writeRecoveryPromptFile writes the rendered recovery prompt beside the binding, under the binding's lock,
// atomically and private (0600), and returns its path. "" with an error when it cannot be written.
//
// The name is fixed, so the previous reset's file is removed first (hadron-cli#3346 D1): a write that then fails
// leaves nothing at the path, because writeAtomic renames into place only once the whole text is written. When the
// binding cannot be located or locked, or the old file cannot be removed, that file can remain (#3358 blind F2);
// the error is returned, so the helper is given --checkpoint only and is never pointed at it.
func writeRecoveryPromptFile(ctx context.Context, prompt string) (string, error) {
	loc, err := locateBinding(ctx, false)
	if err != nil {
		return "", err
	}
	if err := withBindingLockAt(loc, func(h cacheHandle) error {
		if err := h.remove(recoveryPromptFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if prompt == "" {
			return fmt.Errorf("no prompt")
		}
		return writeRecoveryPromptAtomic(h, []byte(prompt))
	}); err != nil {
		return "", err
	}
	return filepath.Join(loc.dir, recoveryPromptFile), nil
}

// writeRelaunchStamp writes the stamp beside the binding, under the binding's
// lock, atomically (a private temp file renamed into place).
func writeRelaunchStamp(ctx context.Context, checkpoint string, now time.Time) error {
	b, _, err := readBindingFile(ctx)
	if err != nil || b == nil || b.WorkerID == "" || b.SessionID == "" {
		return fmt.Errorf("no bound session")
	}
	loc, err := locateBinding(ctx, false)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(delivery.RelaunchStamp{Version: 1, WorkerID: b.WorkerID, SessionID: b.SessionID, Checkpoint: checkpoint, RequestedAt: now.UTC()})
	if err != nil {
		return err
	}
	return withBindingLockAt(loc, func(h cacheHandle) error {
		return h.writeAtomic(delivery.RelaunchStampFile, raw)
	})
}
