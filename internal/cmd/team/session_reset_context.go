package team

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// hadron-cli#4418 (cor:agt:050:27 part 3, Decided 2026-12-19): `team session reset-context` writes the checkpoint
// and the resume claim exactly as `shed` does, then clears the agent IN PLACE: a detached helper types the agent's
// own clear command into the agent's own Orca terminal, then one line that boots the cleared context. It never ends,
// signals or relaunches an agent (earlier versions did, by pid, by exit helper, or by hand: hadron-cli#2161, #3299).

// AgentPIDEnv is the pid the host's Orca launch exported for the agent. A reset no longer reads it; the name stays
// for the code that does (the host launch, the delivery stamp).
const AgentPIDEnv = delivery.AgentPIDEnv

const (
	// The receipt's shape is a public contract (--json): since #4418 nothing is relaunched and no exit helper
	// consumes a prompt file, so these two fields are always "none" and stay only so the shape does not change.
	relaunchNone   = "none"
	promptFileNone = "none"

	agentNone = "none"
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

func newCmdSessionResetContext(f *cmdutil.Factory) *cobra.Command {
	o := &shedOptions{resetContext: true}
	var noTerminalCheck, clearHelper, showStatus bool
	cmd := &cobra.Command{
		Use:   "reset-context [--note-file <path>] [--transcript <path>] [--print-prompt] [--authored-with <task> --authored-revision <n> | --authored-with none --authored-reason <text>]",
		Short: "Reset your context: checkpoint, then clear this agent in place (nothing is ended)",
		Long: `Reset this worktree's worker context and come back at once, in the same
session, in the same agent process. In order:

  1. the terminal check, before anything is written (below);
  2. the checkpoint node, ` + "`checkpoints:<YYYY-MM-DD-HHMMSS>`" + ` (UTC) in the worker's
     own memory, read back, exactly as ` + "`session shed`" + ` writes its node
     (the note and the transcript tail only, --note-file and --transcript).
     Write a note only when something is in flight that the platform does not
     show; without --note-file the node says so and the recovery prompt names
     no checkpoint;
  3. the resume claim, last of the server writes;
  4. the clear. Nothing is ended, signalled or relaunched, and no stamp is
     written. The receipt says "exit":"clear-pending" and "relaunch":"none",
     and a detached helper starts after it. END YOUR TURN NOW and run nothing
     more: the helper waits until this terminal is idle at an EMPTY prompt (not
     merely idle: text in the box is never typed over), checks again on a fresh
     read of the same terminal and process, types the agent's own clear command
     (/clear for Claude Code, /new for Codex), waits again, and types one line
     that runs ` + "`session boot-prompt`" + `, then ` + "`session take-checkpoint`" + `. A dialog (a
     trust prompt, a menu) is never typed into. It gives up after 15 minutes.
     What became of it: ` + "`session reset-context --status`" + `.

It works for every agent that has a terminal Orca can type into: one a host
launched, one a host relaunched, one you started by hand in an Orca pane. How the
agent was started, and whether its pid is known, do not matter. The terminal is the one
in ` + OrcaTerminalHandleEnv + ` when that is set, else the one terminal this worker's
binding has on this host.

On a Mac with no Orca terminal for this worker, an agent that runs in Terminal.app
or iTerm2 is cleared through that app's own scripting interface, by the same helper
with the same checks. It needs a one-time macOS Automation grant per app (System
Settings > Privacy & Security > Automation: allow the entry macOS lists for amalit (expected to be
the terminal app that runs it) to control Terminal or iTerm2; a person at the Mac does this,
and amalit does not request it itself). It writes only to the one tab whose tty is this agent's, and only when
exactly one tab has it. Without the grant the reset refuses before any write
(reason grant_missing_terminal or grant_missing_iterm2, code -1743, the setup step
named, a line in ~/Library/Logs/amalit/host-run.log); other reasons of this path:
terminal_app_not_running, terminal_app_unreadable, tty_not_unique,
terminal_worktree_mismatch.

Terminal check: before anything is written, the terminal is found and its prompt
box is read, as ` + "`amalit orca terminal input`" + ` reads it. Text in the box refuses
(reason draft), an open menu or question refuses (menu_or_question), and so does
a terminal that cannot be typed into or a screen that cannot be read: no_terminal
(no terminal of this worker on this host, as on a laptop with no Orca),
orca_unreachable, no_binding (the binding cannot be read), clear_unsupported (this
platform cannot start the helper), probe_failed (the read failed some other way) or
any other unknown reason of that command. A refusal exits 5 with nothing written
but its line in the reset log (below) and nothing ended; wait, or ask the person. With no terminal to type into, run
` + "`session shed`" + ` and type /clear yourself. --no-terminal-check skips only the
reading of the box, never the finding of the terminal; use it only when sure
nobody is there. A busy screen with an empty box is the ordinary self-reset and
goes ahead. Limits: Claude Code draws a queued message as a hint in the box,
which reads as a draft and refuses (other agents are not known to); a person present but
silent is not detectable. The box is read once before anything is written; the
helper checks it again before it types.

--print-prompt  print the recovery prompt this reset would hand on, and nothing
          else: no node, no claim, no stamp, no signal, no helper. The note file
          is not read; given --note-file, the prompt names
          ` + "`session take-checkpoint`" + `, which a reset at this moment would register.

--json prints {"status":"written|failed","node","claim":"written|failed|none",
"relaunch":"none","exit":"clear-pending|none","reason",
"handover":"registered|cleared|failed|none","promptFile":"none"}.
"relaunch" and "promptFile" are always "none" and stay for the receipt's shape.
handover is the checkpoint hand-over:
registered (the node is registered for ` + "`session take-checkpoint`" + `), cleared (no
note or transcript, or a reset that failed: an explicit none is registered),
failed (the registration was refused or lost twice, or a failed reset could not
send its clear; the recovery prompt then
names the node inline when there is one, else says none, and has the next
context run ` + "`session take-checkpoint --discard`" + ` once), none (nothing was
registered).
"clear-pending" is NOT success, and READ STDERR before you end your turn: a helper that could not start says so there ("type /clear yourself"), while this receipt still says clear-pending. The helper's outcome is the record
hadron-team-reset-status.json beside the session binding (mode 0600; version 1;
outcome cleared, clear_unconfirmed, trigger_unconfirmed, blocked_dialog, clear_not_started, trigger_not_started,
terminal_mismatch, timeout, draft or helper_not_started; the checkpoint and,
when Orca refused a send, its error code; how the clear's call ended
(clearReply accepted|refused|killed|exec_failed|malformed, clearStages, clearMs);
the last step reached; no screen or prompt text), which
--status reads: ` + "`session reset-context --status [--json]`" + ` prints
{"outcome":"none|pending|<an outcome above>","sessionId","checkpoint","startedAt",
"finishedAt","orcaCode","clearReply","clearStages","clearMs","step","logFile"}
(step: turn_end, clear, recovery_line or recovery) and writes and sends nothing ("pending": the helper
runs, or died; it never outlives 15 minutes). A receipt that cannot be written
starts no helper, and a helper that cannot start is said on stderr: type /clear
yourself, then run ` + "`session boot-prompt`" + `. This path is not built for Windows.
Exit 0 unless the command line is wrong (exit 2) or the reset is refused (exit 5).

--status  print what became of the last clear-based reset, and nothing else.

The reset log: every reset, and every refusal of the terminal check, leaves one
line in hadron-team-reset-log.jsonl beside the session binding (mode 0600; the
newest 200 within 90 days): the step it reached, its outcome and reason, how
each Orca send ended, the agent and CLI versions. It holds no screen or prompt
text. A screen line the check could not match is kept apart, in
hadron-team-reset-unmatched.jsonl (0600, the newest 20); its text is never printed. The
refusal for an unreadable screen says where that line is (a code, its row from the bottom
and its length), so a footer the check does not know can be told from a menu.
` + "`amalit team host reset-report`" + ` counts the logs of this host's worktrees.`,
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
			// The reset is the agent's own clear, typed into its own Orca terminal (cor:agt:050:27 part 3): it needs a
			// terminal to type into and no proof of how the agent was launched. When none can be found it refuses
			// HERE, before a checkpoint or a claim is written (hadron-cli#4418).
			handle, reason, unmatched, where := clearTerminal(cmd.Context(), f, noTerminalCheck)
			if reason != "" {
				// cli#4578: a refusal waiting cannot cure is said once to whoever this worker reports to.
				noteUncurableRefusal(cmd.Context(), f, reason)
				logRefusal(cmd.Context(), reason, unmatched, time.Now())
				logGrantRefusal(reason, time.Now())
				return refuseResetContextAt(reason, where)
			}
			o.clearHandle = handle
			return runResetContext(cmd.Context(), f, *o, commandPrefix(cmd))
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

// leftoverHelperNotice prints one stderr line for each session-exit-helper file still in the config directory (amalit)
// or the legacy one (hadron): the reset no longer reads it (cli#4418), so a host that kept its helper would otherwise
// get the in-place clear with no hint that the helper is ignored (cli#4430). Nothing under --json and nothing when no
// file exists. ANY stat error means no hint (not only "does not exist": a path that cannot be read, a dangling link or an
// unresolvable directory is not a file to tell anyone to delete), and so does a directory of that name: the hint never
// changes the result or the exit code. A file is named once even when both directories lead to it (a legacy directory
// that links to the new one), under the config directory's path. prefix is the command's own "<binary>: <path>:".
func leftoverHelperNotice(f *cmdutil.Factory, prefix string) {
	if f.JSON {
		return
	}
	var bases []string
	if dir, err := config.Dir(); err == nil {
		bases = append(bases, dir)
	}
	if dir, err := config.LegacyDir(); err == nil {
		bases = append(bases, dir)
	}
	var seen []os.FileInfo
	for _, base := range bases {
		path := filepath.Join(base, "session-exit-helper")
		st, err := os.Stat(path)
		if err != nil || st.IsDir() {
			continue
		}
		if slices.ContainsFunc(seen, func(o os.FileInfo) bool { return os.SameFile(o, st) }) {
			continue
		}
		seen = append(seen, st)
		_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "%s %s is no longer used (a reset clears in place and runs no exit helper); you can delete it\n", prefix, path)
	}
}

// commandPrefix is the "<binary>: <subcommand path>:" a line of this command's stderr starts with, taken from the
// command itself: "amalit: team session reset-context:" for `amalit team session reset-context`.
func commandPrefix(cmd *cobra.Command) string {
	binary, path, found := strings.Cut(cmd.CommandPath(), " ")
	if !found {
		return binary + ":"
	}
	return binary + ": " + path + ":"
}

func runResetContext(ctx context.Context, f *cmdutil.Factory, o shedOptions, prefix string) error {
	leftoverHelperNotice(f, prefix)
	shed := runShed(ctx, f, o)
	out := shed.dto
	d := resetContextDTO{Status: out.Status, Node: out.Node, Claim: out.Claim, Relaunch: relaunchNone, Exit: agentNone, Reason: out.Reason, Handover: out.Handover, PromptFile: promptFileNone}
	clearing := out.Status == shedWritten && out.Node != nil
	if clearing {
		// A clear ends nothing and asks no host to relaunch: there is no stamp and no signal on any path.
		d.Exit = agentClearPending
	}
	if line := stderrLine(d.Reason != nil && (d.Status == shedFailed || d.Claim == shedClaimFailed), d.Reason, d.Handover); line != "" {
		_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "amalit: team session reset-context: %s\n", line)
	}
	receiptErr := output.Write(f.IOStreams, f.JSON, d, func(w io.Writer) error {
		if d.Status == shedFailed {
			return nil
		}
		node := ""
		if d.Node != nil {
			node = *d.Node
		}
		_, e := fmt.Fprintf(w, "✓ context reset %s: %s (claim: %s)\n", d.Status, node, d.Claim)
		if e == nil && d.Exit == agentClearPending {
			_, e = fmt.Fprintln(w, clearPendingText)
		}
		return e
	})
	if clearing {
		startClear(ctx, f, o, d, receiptErr)
	}
	return nil
}
