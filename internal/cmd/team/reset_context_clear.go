package team

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// hadron-cli#4142 (PR B): the clear-based self reset. A worker that no host launched (a hand-started chat on a
// Mac, or on a Linux developer machine) cannot be ended and relaunched, so `team session reset-context` leaves its
// agent alone: it writes the checkpoint and the claim, and a detached helper types the agent's own clear command
// into the agent's own Orca terminal when that terminal is idle at an empty prompt, then one line that boots the
// cleared context from the checkpoint. It writes no relaunch stamp, ends nothing, signals nothing.

const (
	// agentClearPending is the receipt's exit value on this path. Like helper-pending it is NOT
	// success: the helper acts after the receipt, and what became of it is in the status record.
	agentClearPending = "clear-pending"

	// OrcaTerminalHandleEnv is the terminal Orca opened this agent in; the parent reads it once and hands it on.
	OrcaTerminalHandleEnv = "ORCA_TERMINAL_HANDLE"

	resetRequestFile = "hadron-team-reset-request.json"
	resetStatusFile  = "hadron-team-reset-status.json"

	// clearHelperDeadline is the helper's whole life (ruling R11): a turn can be long, and afterwards nothing is typed.
	clearHelperDeadline = 15 * time.Minute
	clearHelperPoll     = 2 * time.Second
)

// Status record outcomes (a local, versioned contract).
const (
	resetCleared = "cleared"
	// resetClearUnconfirmed: the recovery line was typed, but nothing proved the clear took effect: its reply was lost
	// (cli#4576), or the session hook had fired and sent no stamp (cli#4578).
	resetClearUnconfirmed  = "clear_unconfirmed"
	resetBlockedDialog     = "blocked_dialog"
	resetClearNotStarted   = "clear_not_started"
	resetTriggerNotStarted = "trigger_not_started"
	// reasonNoPointer is the receipt's reason for a prompt-first trigger_not_started: a prompt reached the fresh
	// conversation first and the hook printed no pointer into it (cli#4601).
	reasonNoPointer = "pointer_not_printed"
	// resetTriggerUnconfirmed: the reply to the recovery line was lost, so it may have been typed. It is never retyped
	// (a second send could double it), and the record does not say it was not started (cli#4576).
	resetTriggerUnconfirmed = "trigger_unconfirmed"
	resetTerminalMismatch   = "terminal_mismatch"
	resetTimeout            = "timeout"
	resetDraft              = "draft"
	resetHelperNotStarted   = "helper_not_started"
	resetPending            = "pending"
	resetNone               = "none"
	// resetGrantMissing: the terminal app refused the first read (-1743), so nothing was typed (cli#4431); Reason names the app.
	resetGrantMissing = "grant_missing"
)

// clearRequest is what the parent hands the helper, in a 0600 file beside the binding.
type clearRequest struct {
	Version    int       `json:"version"`
	SessionID  string    `json:"sessionId"`
	WorkerID   string    `json:"workerId"`
	Checkpoint string    `json:"checkpoint"`
	Handle     string    `json:"handle"`
	Worktree   string    `json:"worktree"`
	StartedAt  time.Time `json:"startedAt"`
	// ResetID names this reset for the session hook's stamps (cli#4578): the hook stamps a reset by this id and only
	// while it is pending. Empty on a request an older release wrote, which the hook then leaves alone.
	ResetID string `json:"resetId,omitempty"`
	// ClearTypedAt is when the helper was about to type /clear, written before it sends (cli#4578): a SessionStart
	// "clear" older than it is not this reset's, and a Stop after it is not the turn that asked for the reset.
	ClearTypedAt *time.Time `json:"clearTypedAt,omitempty"`
	// HelperPid and HelperStart name the helper process (#4173): the pid, and a start token a reused pid cannot
	// share. Both are zero while the request is being written and when the token cannot be read; the age rule then
	// stands in.
	HelperPid   int    `json:"helperPid,omitempty"`
	HelperStart string `json:"helperStart,omitempty"`
	// For the log (cli#4577): the worker's name and the agent tool and version the parent ran under (the reset's ID is
	// ResetID above). Codes and names only.
	WorkerName string     `json:"workerName,omitempty"`
	Agent      resetAgent `json:"agent,omitempty"`
}

// resetStatus is the helper's record: what became of the clear. It holds no screen text, no prompt text and no
// path beyond the binding's own.
type resetStatus struct {
	Version    int       `json:"version"`
	SessionID  string    `json:"sessionId"`
	Checkpoint string    `json:"checkpoint"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`
	Outcome    string    `json:"outcome"`
	OrcaCode   string    `json:"orcaCode,omitempty"`
	// ResetID, Signal and the fields after it say HOW the clear was judged finished (cli#4578), for the record.
	ResetID string `json:"resetId,omitempty"`
	// Signal: "hook" (the tool's SessionStart stamped the clear finished), "clear_unconfirmed" (the hook had fired in
	// this session but no stamp came in time, so the full screen check judged), "none" (no hook, or one that had not
	// fired: the screen check, as before the hook existed).
	Signal string `json:"signal,omitempty"`
	// SignalAt is the hook's stamp for the clear.
	SignalAt *time.Time `json:"signalAt,omitempty"`
	// RecoveryLine: "typed", "not_typed_prompt_first" (a prompt had gone into the fresh conversation, which already
	// holds the pointer) or "not_typed_refused" (the narrow check refused; Reason says why).
	RecoveryLine string `json:"recoveryLine,omitempty"`
	// Reason is the narrow check's refusal when RecoveryLine is "not_typed_refused", or "pointer_not_printed" for a
	// prompt-first trigger_not_started (no pointer reached the fresh conversation).
	Reason string `json:"reason,omitempty"`
	// How the call that typed the clear ended (cli#4576): the class (accepted, refused, killed, exec_failed, malformed), Orca's
	// stages and the call's duration. Codes and numbers only; no screen or prompt text.
	ClearReply  string   `json:"clearReply,omitempty"`
	ClearStages []string `json:"clearStages,omitempty"`
	ClearMs     int64    `json:"clearMs,omitempty"`
	// Step is the last step the attempt reached (cli#4577): turn_end, clear, recovery_line or recovery.
	Step string `json:"step,omitempty"`
}

// clearTriggerText is the one line typed after the clear: it boots the cleared context from the boot prompt, then
// the checkpoint, the order of the recovery prompt (#3620).
func clearTriggerText() string {
	return "[amalit reset] Your context was cleared. Run `amalit team session boot-prompt` and follow it, then run `amalit team session take-checkpoint` once and read what it names as status only."
}

// typeStep is orca.TypeAtEmptyPrompt; a variable only so a test stands in for Orca.
var typeStep = orca.TypeAtEmptyPrompt

// startClearHelper starts the detached helper; a variable only so a test counts and orders the call.
var startClearHelper = spawnClearHelper

// helperAlive and helperToken are the liveness seams (#4173): whether a pid is running, and its start token. Variables
// only so a test stands in for the process table.
var (
	helperAlive = pidAlive
	helperToken = procStartToken
)

// clearHelperDeps are the helper's seams.
type clearHelperDeps struct {
	client orca.Terminals
	// grantProblem, for a terminal-app request, answers a refusal code when the app may not be driven (cli#4431); nil for Orca.
	grantProblem func(context.Context) string
	clock        orca.TypeClock
	record       func(resetStatus) error
	// The session hook's seams (cli#4578). hookFired says the hook has run in this session (until it has, the reset
	// treats it as absent); markTyped stamps the request with the moment /clear is about to be typed; signal reads the
	// hook's stamps for this reset. All nil in a test that stands for "no hook".
	hookFired  func() bool
	markTyped  func(time.Time) error
	signal     func() (resetSignal, bool)
	signalWait time.Duration // how long to wait for the clear's stamp; 0 is clearSignalWait
	// log appends the attempt's entry and keeps an unmatched screen line apart (cli#4577); nil writes no log.
	log func(resetLogEntry, string) error
	now func() time.Time
}

const (
	// clearSignalWait is how long the helper waits for the hook's "the clear finished" stamp (cli#4578 part 2).
	clearSignalWait = 60 * time.Second
	// clearSignalPoll is how often it looks for it.
	clearSignalPoll = 500 * time.Millisecond
	// resetRefusedAfterClear: the clear finished and the narrow check refused the recovery line (see Reason).
	resetRefusedAfterClear = "refused_after_clear"

	signalHook        = "hook"
	signalUnconfirmed = "clear_unconfirmed"
	signalNone        = "none"
	recoveryTyped     = "typed"
	recoveryPrompt    = "not_typed_prompt_first"
	recoveryRefused   = "not_typed_refused"
)

// runClearHelperWith is the helper's whole job for one request: type the clear, then the recovery line, and record what
// became of it. It never pins, signals or ends an agent: a clear that did not start sends no recovery line, and nothing
// is retried.
//
// How it knows the clear has finished (cli#4578): when the session hook has fired in this session, the tool's own
// SessionStart "clear" stamp, never a timer. The recovery line is then typed after the narrow check of the prompt box
// (no idle proof: a fresh conversation has no turn running), unless a prompt went into it first (it already holds the
// pointer) or the box holds a draft or a dialog. With no stamp in a minute it records clear_unconfirmed and falls back to
// the full screen check, as it does when there is no hook at all. It never types the recovery line on a timer alone.
func runClearHelperWith(ctx context.Context, d clearHelperDeps, req clearRequest) resetStatus {
	st := resetStatus{Version: 1, SessionID: req.SessionID, Checkpoint: req.Checkpoint, StartedAt: req.StartedAt, ResetID: req.ResetID, Signal: signalNone}
	entry := newResetLogEntry(req.StartedAt, req.WorkerName, req.SessionID, req.Checkpoint, req.ResetID, req.Agent)
	unmatched := ""
	waitedOn := recoveryWaitedOnScreen // what the recovery line waited on, for the log (cli#4577)
	// finish records the outcome and the step it reached; the log entry says the same, except that a clear whose
	// recovery line never went through is not_recovered there, with the helper's outcome as the reason (cli#4577).
	finish := func(outcome, code, step string) resetStatus {
		// Orca's code is vetted here, once, so the status file, the log and the answer carry the same checked value (cli#4675).
		code = optionalCode(code)
		st.Outcome, st.OrcaCode, st.Step, st.FinishedAt = outcome, code, step, d.now()
		if d.record != nil {
			_ = d.record(st) // a record that cannot be written leaves the request in place: --status says pending
		}
		if d.log != nil {
			entry.Step, entry.Outcome, entry.OrcaCode, entry.FinishedAt = step, outcome, code, st.FinishedAt
			if step == stepRecoveryLine && outcome != resetTriggerUnconfirmed {
				entry.Outcome, entry.Reason = logNotRecovered, outcome
			}
			if step == stepRecoveryLine || step == stepRecovery {
				entry.Recovery = &resetRecovery{WaitedOn: waitedOn, Events: []string{}}
			}
			_ = d.log(entry, unmatched) // the log is a record, not the reset: a failed write changes nothing here
		}
		return st
	}
	// stop ends at a step that did not go through: a refusal of the send itself is at that send's step, anything that
	// held the screen back is at the wait before it.
	stop := func(r orca.TypeResult, notStarted, sendStep, waitStep string) resetStatus {
		if r.Unmatched != "" {
			unmatched = r.Unmatched
		}
		switch r.Outcome {
		case orca.TypeBlockedDialog:
			return finish(resetBlockedDialog, "", waitStep)
		case orca.TypeDraft:
			return finish(resetDraft, "", waitStep)
		case orca.TypeMismatch:
			return finish(resetTerminalMismatch, "", waitStep)
		case orca.TypeNotStarted:
			return finish(notStarted, r.OrcaCode, sendStep)
		case orca.TypeRefused:
			st.RecoveryLine, st.Reason = recoveryRefused, r.Reason
			switch r.Reason {
			case "draft":
				return finish(resetDraft, "", waitStep)
			case "menu_or_question":
				return finish(resetBlockedDialog, "", waitStep)
			}
			return finish(resetRefusedAfterClear, "", waitStep)
		case orca.TypeUnconfirmed:
			return finish(resetTriggerUnconfirmed, "", sendStep)
		}
		return finish(resetTimeout, "", waitStep)
	}
	// A terminal app whose Automation grant is gone writes nothing: the read that finds it out comes first (cli#4431).
	if d.grantProblem != nil {
		if code := d.grantProblem(ctx); code != "" {
			st.Reason = code
			logGrantRefusal(code, d.now()) // the host agent's log names it too, beside the reset log's record
			return finish(resetGrantMissing, "", stepCheck)
		}
	}
	hookOn := d.hookFired != nil && d.signal != nil && req.ResetID != "" && d.hookFired()
	entry.SessionHook = hookOn
	// Before the clear, "the turn has ended" is the hook's Stop stamp when the hook is on, the screen's own idle proof
	// otherwise. The box is judged the narrow way either way: with no stamp the full proof ALSO has to pass, so a hook
	// that is absent changes nothing.
	turnEnded := func() (bool, bool) {
		if !hookOn {
			return false, false
		}
		// The hook settles it only when it has a stamp. With none the screen's own full idle proof judges the turn, as
		// without a hook: a hook that stopped working after it was seen (a stale path, a removed entry) must never hold a
		// reset for the helper's whole deadline.
		if sg, ok := d.signal(); ok && sg.TurnStoppedAt != nil {
			return true, true
		}
		return false, false
	}
	// The clear needs only Orca's acceptance, as `orca terminal context reset` does: whether Orca reports a started
	// turn for a slash command is unobserved, and the recovery line (an ordinary prompt) is the one seen to start one.
	first := typeStep(ctx, d.client, orca.TypeStep{
		Handle: req.Handle, Worktree: req.Worktree, Narrow: true, TurnEnded: turnEnded,
		Text: func(family string) (string, bool) {
			text, ok := orca.ClearCommandFor(family)
			if ok && hookOn && d.markTyped != nil {
				// Before the send, so the hook can tell this clear from one a person typed on their own. If it cannot
				// be written no stamp will come, and the helper falls back to the screen check after a minute.
				_ = d.markTyped(d.now())
			}
			return text, ok
		},
	}, d.clock)
	st.ClearReply, st.ClearStages, st.ClearMs = first.Reply, safeStages(first.Stages), first.Elapsed.Milliseconds()
	if c, ok := logCall(stepClear, first); ok {
		entry.Calls = append(entry.Calls, c)
	}
	// A lost reply (killed at the bound, or unreadable) says nothing about whether the clear was typed: the helper goes on to
	// the second step under its ordinary screen check and records clear_unconfirmed, never cleared. Only an explicit
	// refusal stops it (cli#4576). Known limit: if the clear never ran, the recovery line reaches the old conversation,
	// which re-reads its boot prompt with its context intact: the lesser harm, and never recorded as cleared.
	unconfirmed := first.Outcome == orca.TypeUnconfirmed
	if first.Outcome != orca.TypeSent && !unconfirmed {
		return stop(first, resetClearNotStarted, stepClear, stepTurnEnd)
	}
	recovery := orca.TypeStep{
		Handle: req.Handle, Worktree: req.Worktree, Incarnation: first.Incarnation, NeedTurn: true,
		AfterClear: true, // the screen path only (cli#4576): the narrow reader the hook path sets below never reads it, by design
		Text:       func(string) (string, bool) { return clearTriggerText(), true },
	}
	if hookOn {
		if sg, ok := d.awaitClearFinished(ctx); ok {
			waitedOn = recoveryWaitedOnHook
			st.Signal, st.SignalAt = signalHook, sg.ClearFinishedAt
			if sg.PromptSubmittedAt != nil {
				// A prompt is in the fresh conversation; typing the line now would be typed into that turn. When the hook
				// printed the pointer at SessionStart the conversation already holds the way back. When it did not (no
				// recover file: cli#4576 not landed, or the file was not there), nothing recovered it: the line is not
				// typed, and the outcome says so instead of cleared.
				st.RecoveryLine = recoveryPrompt
				if sg.PointerPrintedAt == nil {
					st.Reason = reasonNoPointer
					return finish(resetTriggerNotStarted, "", stepRecoveryLine)
				}
				return finish(resetCleared, "", stepRecovery)
			}
			recovery.Narrow, recovery.SkipTurn, recovery.NoWait = true, true, true
			second := typeStep(ctx, d.client, recovery, d.clock)
			if c, ok := logCall(stepRecoveryLine, second); ok {
				entry.Calls = append(entry.Calls, c)
			}
			if second.Outcome != orca.TypeSent {
				return stop(second, resetTriggerNotStarted, stepRecoveryLine, stepRecoveryLine)
			}
			st.RecoveryLine = recoveryTyped
			return finish(resetCleared, "", stepRecovery)
		}
		st.Signal = signalUnconfirmed
	}
	// No hook, or no stamp in time: today's path. Let the agent finish clearing: its screen can still show the old idle
	// prompt for a moment after the command was accepted, and the line belongs in the fresh context, not the old one.
	if d.clock.Sleep != nil {
		_ = d.clock.Sleep(ctx, d.clock.Poll)
	}
	second := typeStep(ctx, d.client, recovery, d.clock)
	if c, ok := logCall(stepRecoveryLine, second); ok {
		entry.Calls = append(entry.Calls, c)
	}
	if second.Outcome != orca.TypeSent {
		return stop(second, resetTriggerNotStarted, stepRecoveryLine, stepRecoveryLine)
	}
	st.RecoveryLine = recoveryTyped
	// The hook had fired in this session but sent no stamp: nothing proves the clear took effect, whatever the screen
	// showed, so it is never recorded as cleared. With no hook at all the record is what it was before the hook existed
	// (cli#4576): cleared for an accepted clear, clear_unconfirmed when the clear's reply was lost.
	if unconfirmed || st.Signal == signalUnconfirmed {
		return finish(resetClearUnconfirmed, "", stepRecovery) // clearReply says why; orcaCode stays Orca's own refusal code
	}
	return finish(resetCleared, "", stepRecovery)
}

// awaitClearFinished waits for the hook's stamp that this reset's clear has finished, up to clearSignalWait. It reads the
// stamp and nothing else: a screen that looks cleared is not the signal.
func (d clearHelperDeps) awaitClearFinished(ctx context.Context) (resetSignal, bool) {
	wait := d.signalWait
	if wait <= 0 {
		wait = clearSignalWait
	}
	until := d.clock.Now().Add(wait)
	for {
		if sg, ok := d.signal(); ok && sg.ClearFinishedAt != nil {
			return sg, true
		}
		if ctx.Err() != nil || !d.clock.Now().Before(until) || d.clock.Sleep == nil {
			return resetSignal{}, false
		}
		if err := d.clock.Sleep(ctx, clearSignalPoll); err != nil {
			return resetSignal{}, false
		}
	}
}

// clearHelperDepsFor is the helper's real seams: Orca, the clock, and the record written under the binding's lock.
func clearHelperDepsFor(f *cmdutil.Factory, loc bindingLoc, req clearRequest) clearHelperDeps {
	now := time.Now
	var client orca.Terminals = orca.NewTypingClient(f)
	if mc := macClientFor(req.Handle); mc != nil {
		client = mc // a terminal app on a Mac with no Orca (cli#4431): the same engine, another surface
	}
	return clearHelperDeps{
		client: client,
		grantProblem: func(ctx context.Context) string {
			return macGrantProblem(ctx, req.Handle)
		},
		clock: orca.TypeClock{
			Now: now, Poll: clearHelperPoll, Deadline: now().Add(clearHelperDeadline),
			Sleep: func(ctx context.Context, d time.Duration) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(d):
					return nil
				}
			},
		},
		record:    recordClearResult(loc),
		log:       resetLogWriter(loc),
		now:       now,
		hookFired: func() bool { return hookFiredIn(loc, req.SessionID) },
		markTyped: markClearTyped(loc, req.ResetID),
		signal: func() (resetSignal, bool) {
			sg, ok := readResetSignalAt(loc)
			return sg, ok && signalIsFor(sg, req)
		},
	}
}

// signalIsFor says the hook's stamps are THIS reset's: its id and its session. A stale file of an earlier reset, or of
// another session, never ends the wait.
func signalIsFor(sg resetSignal, req clearRequest) bool {
	return req.ResetID != "" && sg.ResetID == req.ResetID && sg.SessionID == req.SessionID
}

// markClearTyped stamps the pending request with the moment /clear is about to be typed (cli#4578), so the hook can tell
// this reset's clear from one a person typed on their own. It writes nothing over a request that is no longer this
// reset's.
func markClearTyped(loc bindingLoc, resetID string) func(time.Time) error {
	return func(at time.Time) error {
		return withBindingLockAt(loc, func(h cacheHandle) error {
			req, ok, err := h.readClearRequest()
			if err != nil {
				return err
			}
			if !ok || req.ResetID != resetID {
				return errors.New("the pending clear is not this reset's")
			}
			t := at.UTC()
			req.ClearTypedAt = &t
			return writeHandleJSON(h, resetRequestFile, req)
		})
	}
}

// recordClearResult is the helper's record: the status, then the request removed.
//
// A second reset while this helper ran moved the request to the checkpoint `take-checkpoint` will return (#4173), so
// the record names the one the request holds NOW, read under the same lock as the write.
func recordClearResult(loc bindingLoc) func(resetStatus) error {
	return func(st resetStatus) error {
		return withBindingLockAt(loc, func(h cacheHandle) error {
			req, ok, rerr := h.readClearRequest()
			if rerr != nil {
				// Whose request it is cannot be told: leave it, and write nothing over it. The caller discards a failed
				// record (the request stands and --status says so), so the error is returned for it to see, not hidden.
				return rerr
			}
			if ok {
				if req.SessionID != st.SessionID || !req.StartedAt.Equal(st.StartedAt) {
					// Another helper's request (a newer reset, after this helper outlived its deadline): neither its
					// checkpoint nor its request is this helper's to take or remove, and --status keeps answering for it.
					return nil
				}
				if req.Checkpoint != "" {
					st.Checkpoint = req.Checkpoint
				}
			} else if prev, perr := h.readHelperRecord(); perr == nil && prev.StartedAt.After(st.StartedAt) {
				// The newer helper already finished and removed its request: its record stands. "Newer" is the wall-clock
				// start the requests carry (UTC, one machine, one worktree). A clock stepped BACK between two resets
				// gives the later one the older start, so an older record can stay; a clock stepped FORWARD keeps the
				// order, and its cost is elsewhere: a request then reads as older than the helper's deadline sooner
				// (helperStands), so a later reset may start a second helper. Either way the next reset writes a fresh
				// record, so the cost is one stale status, nothing more.
				return nil
			}
			if err := writeHandleJSON(h, resetStatusFile, st); err != nil {
				return err
			}
			if err := h.remove(resetRequestFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		})
	}
}

// runClearHelper is the hidden `reset-context --clear-helper`: the detached process. It acts only on the request
// the parent left beside the binding (0600, under the binding's lock); it reads no environment of its own for the
// terminal, and prints nothing.
func runClearHelper(ctx context.Context, f *cmdutil.Factory) error {
	loc, err := locateBinding(ctx, false)
	if err != nil {
		return err
	}
	req, ok, err := readClearRequest(loc)
	if err != nil {
		return err
	}
	if !ok || req.Version != 1 || req.Handle == "" || req.Worktree == "" {
		return exitcode.Newf(exitcode.Usage, "no clear is pending for this worktree")
	}
	if b, _, berr := readBindingFile(ctx); berr != nil || b == nil || b.SessionID != req.SessionID {
		// A request of another session (or one no binding can vouch for) is never acted on, and is dropped.
		_ = removeClearRequest(loc)
		return exitcode.Newf(exitcode.Usage, "the pending clear belongs to another session")
	}
	runClearHelperWith(ctx, clearHelperDepsFor(f, loc, req), req)
	return nil
}

// ---- the request and the record: beside the binding, 0600, written under its lock ----

func writeBindingJSON(loc bindingLoc, name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return withBindingLockAt(loc, func(h cacheHandle) error { return h.writeAtomic(name, raw) })
}

func writeClearRequest(loc bindingLoc, req clearRequest) error {
	return writeBindingJSON(loc, resetRequestFile, req)
}

func writeResetStatus(loc bindingLoc, st resetStatus) error {
	return writeBindingJSON(loc, resetStatusFile, st)
}

func removeClearRequest(loc bindingLoc) error {
	return withBindingLockAt(loc, func(h cacheHandle) error {
		if err := h.remove(resetRequestFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}

func readClearRequest(loc bindingLoc) (clearRequest, bool, error) {
	raw, err := os.ReadFile(filepath.Join(loc.dir, resetRequestFile)) // #nosec G304 -- beside the binding
	return decodeClearRequest(raw, err)
}

// decodeClearRequest reads what a read of the request file gave: absent is (zero, false, nil); anything else that is
// not a request is an error.
func decodeClearRequest(raw []byte, err error) (clearRequest, bool, error) {
	if errors.Is(err, fs.ErrNotExist) {
		return clearRequest{}, false, nil
	}
	if err != nil {
		return clearRequest{}, false, err
	}
	var req clearRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return clearRequest{}, false, fmt.Errorf("the clear request is not readable: %w", err)
	}
	return req, true, nil
}

// decodeHelperRecord reads what a read of the helper's record gave (the record as written, with no reading of the request;
// readResetStatus is what became of the last clear: the request first, then this record).
func decodeHelperRecord(raw []byte, err error) (resetStatus, error) {
	if err != nil {
		return resetStatus{}, err
	}
	var st resetStatus
	return st, json.Unmarshal(raw, &st)
}

// readResetStatus is what became of the last clear: the helper's record, "pending" while its request stands
// (the helper runs, or died; it never outlives clearHelperDeadline), or "none".
func readResetStatus(loc bindingLoc) (resetStatus, error) {
	if req, ok, err := readClearRequest(loc); err != nil {
		return resetStatus{}, err
	} else if ok {
		if !req.StartedAt.IsZero() && time.Since(req.StartedAt) > clearHelperDeadline+time.Minute {
			// The helper never outlives its deadline: a request this old belongs to one that died unrecorded.
			return resetStatus{Version: req.Version, SessionID: req.SessionID, Checkpoint: req.Checkpoint, StartedAt: req.StartedAt, FinishedAt: req.StartedAt.Add(clearHelperDeadline), Outcome: resetTimeout}, nil
		}
		return resetStatus{Version: req.Version, SessionID: req.SessionID, Checkpoint: req.Checkpoint, StartedAt: req.StartedAt, Outcome: resetPending}, nil
	}
	raw, err := os.ReadFile(filepath.Join(loc.dir, resetStatusFile)) // #nosec G304 -- beside the binding
	if errors.Is(err, fs.ErrNotExist) {
		return resetStatus{Outcome: resetNone}, nil
	}
	if err != nil {
		return resetStatus{}, err
	}
	var st resetStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return resetStatus{}, fmt.Errorf("the reset record is not readable: %w", err)
	}
	// A record an older CLI wrote can hold a value that is not a code; it is checked again on the way out, so
	// --status (text and --json) never prints it (cli#4675).
	st.OrcaCode = optionalCode(st.OrcaCode)
	return st, nil
}

// orcaHandle is this process's terminal handle, "" when none.
func orcaHandle() string { return os.Getenv(OrcaTerminalHandleEnv) }

// SetClearHelperStarterForTest replaces the helper's start with fn(handle, checkpoint) and returns a restore func.
// TESTS ONLY, not goroutine-safe.
func SetClearHelperStarterForTest(fn func(handle, checkpoint string) error) func() {
	old := startClearHelper
	startClearHelper = func(_ context.Context, req clearRequest) (int, error) { return 0, fn(req.Handle, req.Checkpoint) }
	return func() { startClearHelper = old }
}

// SetClearHelperStarterWithPidForTest is SetClearHelperStarterForTest for a starter that also names the helper's
// pid. TESTS ONLY, not goroutine-safe.
func SetClearHelperStarterWithPidForTest(fn func(handle, checkpoint string) (int, error)) func() {
	old := startClearHelper
	startClearHelper = func(_ context.Context, req clearRequest) (int, error) { return fn(req.Handle, req.Checkpoint) }
	return func() { startClearHelper = old }
}

// SetHelperProcessForTest replaces the process-table seams: whether a pid runs, and its start token. TESTS ONLY.
func SetHelperProcessForTest(alive func(int) bool, token func(int) (string, error)) func() {
	oa, ot := helperAlive, helperToken
	helperAlive, helperToken = alive, token
	return func() { helperAlive, helperToken = oa, ot }
}

// SetClearTypingForTest replaces the helper's typing with one that records the handle and answers "not started" at
// once, so a test never reaches Orca or waits for the helper's deadline. TESTS ONLY.
func SetClearTypingForTest(typed func(handle string)) func() {
	old := typeStep
	typeStep = func(_ context.Context, _ orca.Terminals, s orca.TypeStep, _ orca.TypeClock) orca.TypeResult {
		typed(s.Handle)
		return orca.TypeResult{Outcome: orca.TypeNotStarted}
	}
	return func() { typeStep = old }
}

// clearPendingText is the receipt's text for the clear path: the agent's part is to end its turn.
const clearPendingText = "clear-pending: a helper clears this conversation once its prompt is idle and empty, then types one line that boots the cleared context from the checkpoint. End your turn now and run nothing more. What became of it: `amalit team session reset-context --status`."

// startClear starts the helper, AFTER the receipt is out: a receipt that could not be written starts nothing (the
// agent has not been told), and a helper that cannot start is said on stderr so the agent clears itself. The
// request is written first, under the binding's lock; the helper acts on nothing else.
func startClear(ctx context.Context, f *cmdutil.Factory, o shedOptions, d resetContextDTO, receiptErr error) {
	fail := func(why string) {
		_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "amalit: team session reset-context: %s: type /clear yourself (/new for Codex), then run `amalit team session boot-prompt` and follow it.\n", why)
	}
	if receiptErr != nil {
		fail("the receipt could not be written, so no helper was started")
		return
	}
	loc, err := locateBinding(ctx, false)
	b, _, berr := readBindingFile(ctx)
	worktree, werr := clearWorktree(ctx)
	if err != nil || berr != nil || b == nil || b.SessionID == "" || werr != nil || d.Node == nil {
		if err == nil && d.Node != nil {
			// --status must not keep answering for the previous reset.
			_ = writeResetStatus(loc, resetStatus{Version: 1, Checkpoint: *d.Node, StartedAt: o.now().UTC(), FinishedAt: o.now().UTC(), Outcome: resetHelperNotStarted, Step: stepTurnEnd})
			e := newResetLogEntry(o.now().UTC(), "", "", *d.Node, "", thisAgent())
			e.Step, e.Outcome, e.FinishedAt = stepTurnEnd, resetHelperNotStarted, o.now().UTC()
			_ = appendResetLog(loc, e, "", o.now())
		}
		fail("the clear helper could not be started (no readable binding or worktree)")
		return
	}
	req := clearRequest{Version: 1, SessionID: b.SessionID, WorkerID: b.WorkerID, Checkpoint: *d.Node, Handle: o.clearHandle, Worktree: worktree, StartedAt: o.now().UTC(), ResetID: newResetID(),
		WorkerName: b.WorkerName, Agent: thisAgent()}
	reportClearLaunch(f.IOStreams.ErrOut, launchClear(ctx, loc, req, o.now), fail)
}

// reportClearLaunch says on stderr what became of a launch, as the agent must read it.
func reportClearLaunch(errOut io.Writer, r clearLaunch, fail func(string)) {
	switch r {
	case clearStandingHelper:
		// One helper per worktree: a second would type a second clear into the same terminal.
		_, _ = fmt.Fprintln(errOut, "amalit: team session reset-context: a clear is already pending for this worktree; no second helper was started, and the pending clear now takes this checkpoint. End your turn. If nothing has cleared after a few minutes, `amalit team session reset-context --status` says what became of it; or type /clear yourself (/new for Codex), then run `amalit team session boot-prompt` and follow it.")
	case clearStandingHelperUnmoved:
		_, _ = fmt.Fprintln(errOut, "amalit: team session reset-context: a clear is already pending for this worktree; no second helper was started, but the pending request could not be updated, so `--status` still names the earlier checkpoint (the cleared context takes this one, the latest registered). End your turn. If nothing has cleared after a few minutes, type /clear yourself (/new for Codex), then run `amalit team session boot-prompt` and follow it.")
	case clearRequestNotWritten:
		fail("the clear helper could not be started (its request could not be written)")
	case clearHelperNotStarted:
		fail("the clear helper could not be started")
	}
}

type clearLaunch int

const (
	clearLaunched clearLaunch = iota
	clearStandingHelper
	clearStandingHelperUnmoved // a helper stands, but the request could not be moved to the new checkpoint
	clearRequestNotWritten
	clearHelperNotStarted
)

// launchClear writes the request and starts the helper, unless a helper already stands. Reading the pending
// request, judging it, writing the new one and starting the helper are ONE step under the binding's lock (#4173), so
// two resets at the same instant never start two helpers and never type the trigger twice.
func launchClear(ctx context.Context, loc bindingLoc, req clearRequest, now func() time.Time) clearLaunch {
	result := clearRequestNotWritten
	lockErr := withBindingLockAt(loc, func(h cacheHandle) error {
		if prev, ok, _ := h.readClearRequest(); ok && helperStands(prev, now()) {
			// The cleared context takes the checkpoint registered LAST (`take-checkpoint`), so the pending request, and
			// so --status, follows it.
			prev.Checkpoint = req.Checkpoint
			if err := writeHandleJSON(h, resetRequestFile, prev); err != nil {
				result = clearStandingHelperUnmoved
				return nil
			}
			result = clearStandingHelper
			return nil
		}
		if err := writeHandleJSON(h, resetRequestFile, req); err != nil {
			return nil
		}
		pid, err := startClearHelper(ctx, req)
		if err != nil {
			_ = h.remove(resetRequestFile)
			_ = writeHandleJSON(h, resetStatusFile, resetStatus{Version: 1, SessionID: req.SessionID, Checkpoint: req.Checkpoint, StartedAt: req.StartedAt, FinishedAt: now().UTC(), Outcome: resetHelperNotStarted, Step: stepTurnEnd})
			e := newResetLogEntry(req.StartedAt, req.WorkerName, req.SessionID, req.Checkpoint, req.ResetID, req.Agent)
			e.Step, e.Outcome, e.FinishedAt = stepTurnEnd, resetHelperNotStarted, now().UTC()
			_ = appendResetLogHeld(h, e, "", now()) // the lock is held: this append must not take it again
			result = clearHelperNotStarted
			return nil
		}
		result = clearLaunched
		if pid > 0 {
			// The helper's identity, for the next reset to tell it from a dead one. A token that cannot be read leaves
			// the pid alone: the age rule then judges a running pid.
			req.HelperPid = pid
			if tok, terr := helperToken(pid); terr == nil {
				req.HelperStart = tok
			}
			_ = writeHandleJSON(h, resetRequestFile, req)
		}
		return nil
	})
	if lockErr != nil {
		return clearRequestNotWritten
	}
	return result
}

// writeHandleJSON writes a file beside the binding through the lock's own handle (the lock is already held).
func writeHandleJSON(h cacheHandle, name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return h.writeAtomic(name, raw)
}

type helperLiveness int

const (
	helperUnknown helperLiveness = iota // nothing shows it either way: the age rule judges
	helperLive
	helperDead
)

// helperLivenessOf judges a pending request's helper by its pid and start token. Dead only when it can be shown: the
// pid is not running, or it runs with another start token (the pid was reused). Live only when the token still
// matches. No pid, no recorded token, or a token that cannot be read now is unknown, never dead.
func helperLivenessOf(req clearRequest) helperLiveness {
	if req.HelperPid <= 0 {
		return helperUnknown
	}
	if !helperAlive(req.HelperPid) {
		return helperDead
	}
	if req.HelperStart == "" {
		return helperUnknown
	}
	cur, err := helperToken(req.HelperPid)
	if err != nil {
		return helperUnknown
	}
	if cur == req.HelperStart {
		return helperLive
	}
	return helperDead
}

// helperStands: a helper is standing when its request is inside the helper's life and nothing shows it dead.
func helperStands(req clearRequest, now time.Time) bool {
	if now.Sub(req.StartedAt) >= clearHelperDeadline {
		return false
	}
	return helperLivenessOf(req) != helperDead
}

// newResetID names one reset for the hook's stamps and the record: 64 random bits, hex.
func newResetID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

// clearWorktree is this worktree's root with symlinks resolved, the path Orca must report for the terminal.
//
// In a directory that is not a git checkout (cli#1391) there is no top level to ask git for: the directory itself, with symlinks
// resolved, is the worktree, the same directory the binding cache lives in (cli#4763). Only git's own "not a git repository" (or
// no git binary) makes a directory plain; any other git failure stays the error it was.
func clearWorktree(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		if os.Getenv(GitDirEnv) == "" {
			if _, plain, _ := gitDirOrPlain(ctx); plain {
				cwd, werr := workingDir()
				if werr != nil {
					return "", werr
				}
				return filepath.EvalSymlinks(cwd)
			}
		}
		return "", err
	}
	return filepath.EvalSymlinks(strings.TrimSpace(string(out)))
}

// resetStatusDTO is the stable --json of `reset-context --status`.
type resetStatusDTO struct {
	Outcome    string  `json:"outcome"`
	SessionID  *string `json:"sessionId"`
	Checkpoint *string `json:"checkpoint"`
	StartedAt  *string `json:"startedAt"`
	FinishedAt *string `json:"finishedAt"`
	OrcaCode   *string `json:"orcaCode"`
	// cli#4578: how the clear was judged finished and what became of the recovery line. Null on a record an older
	// release wrote and while the reset is pending.
	ResetID      *string `json:"resetId"`
	Signal       *string `json:"signal"`
	SignalAt     *string `json:"signalAt"`
	RecoveryLine *string `json:"recoveryLine"`
	Reason       *string `json:"reason"`
	// ClearReply, ClearStages and ClearMs: how the clear's call ended (cli#4576); null, [] and null when no call was made.
	ClearReply  *string  `json:"clearReply"`
	ClearStages []string `json:"clearStages"`
	ClearMs     *int64   `json:"clearMs"`
	// Step is the last step the reset reached, null when the record has none (pending, none, or older than cli#4577);
	// LogFile is the reset log's path, where every attempt and refusal is kept (cli#4577).
	Step    *string `json:"step"`
	LogFile string  `json:"logFile"`
}

func printResetStatus(ctx context.Context, f *cmdutil.Factory) error {
	loc, err := locateBinding(ctx, false)
	if err != nil {
		return err
	}
	st, err := readResetStatus(loc)
	if err != nil {
		return exitcode.Newf(exitcode.Error, "%v", err)
	}
	str := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	ts := func(t time.Time) *string {
		if t.IsZero() {
			return nil
		}
		s := t.UTC().Format(time.RFC3339)
		return &s
	}
	var signalAt *string
	if st.SignalAt != nil {
		signalAt = ts(*st.SignalAt)
	}
	d := resetStatusDTO{Outcome: st.Outcome, SessionID: str(st.SessionID), Checkpoint: str(st.Checkpoint), StartedAt: ts(st.StartedAt), FinishedAt: ts(st.FinishedAt), OrcaCode: str(st.OrcaCode),
		ResetID: str(st.ResetID), Signal: str(st.Signal), SignalAt: signalAt, RecoveryLine: str(st.RecoveryLine), Reason: str(st.Reason),
		ClearReply: str(st.ClearReply), ClearStages: append([]string{}, st.ClearStages...),
		Step: str(st.Step), LogFile: filepath.Join(loc.dir, resetLogFile)}
	if st.ClearReply != "" {
		d.ClearMs = &st.ClearMs
	}
	return output.Write(f.IOStreams, f.JSON, d, func(w io.Writer) error {
		line := "last clear-based reset: " + d.Outcome
		if d.Checkpoint != nil {
			line += " (checkpoint " + *d.Checkpoint + ")"
		}
		if d.OrcaCode != nil {
			line += " [orca: " + *d.OrcaCode + "]"
		}
		if d.Signal != nil && d.RecoveryLine != nil {
			line += " (clear finished by: " + *d.Signal + "; recovery line: " + *d.RecoveryLine + ")"
		}
		if d.ClearReply != nil {
			line += fmt.Sprintf(" [clear call: %s, %d ms]", *d.ClearReply, st.ClearMs)
		}
		if d.Step != nil {
			line += "\nstep: " + *d.Step
		}
		line += "\nlog: " + d.LogFile
		_, e := fmt.Fprintln(w, line)
		return e
	})
}

// readClearRequest and readHelperRecord on the handle: the same reads for a caller that holds the lock. They go
// through the lock's handle (for a plain directory, the directory that was secured, #3876), so the decision is made
// on the directory the write goes to, not on whatever the path names by then.
func (h cacheHandle) readClearRequest() (clearRequest, bool, error) {
	raw, err := h.readFile(resetRequestFile)
	return decodeClearRequest(raw, err)
}

func (h cacheHandle) readHelperRecord() (resetStatus, error) {
	raw, err := h.readFile(resetStatusFile)
	return decodeHelperRecord(raw, err)
}

// safeStages keeps the clear call's stages that look like Orca's own stage names (lower-case words and underscores, short),
// at most eight: the record's "no screen text" rests on this check, not on what Orca puts in a stage (cli#4576).
func safeStages(in []string) []string {
	var out []string
	for _, st := range in {
		if len(out) == 8 || len(st) == 0 || len(st) > 32 || strings.Trim(st, "abcdefghijklmnopqrstuvwxyz_") != "" {
			continue
		}
		out = append(out, st)
	}
	return out
}
