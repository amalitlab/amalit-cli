package team

import (
	"context"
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
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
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
	resetCleared           = "cleared"
	resetBlockedDialog     = "blocked_dialog"
	resetClearNotStarted   = "clear_not_started"
	resetTriggerNotStarted = "trigger_not_started"
	// resetTriggerUnconfirmed: the reply to the recovery line was lost, so it may have been typed. It is never retyped
	// (a second send could double it), and the record does not say it was not started (cli#4576).
	resetTriggerUnconfirmed = "trigger_unconfirmed"
	resetTerminalMismatch   = "terminal_mismatch"
	resetClearUnconfirmed   = "clear_unconfirmed"
	resetTimeout            = "timeout"
	resetDraft              = "draft"
	resetHelperNotStarted   = "helper_not_started"
	resetPending            = "pending"
	resetNone               = "none"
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
	// HelperPid and HelperStart name the helper process (#4173): the pid, and a start token a reused pid cannot
	// share. Both are zero while the request is being written and when the token cannot be read; the age rule then
	// stands in.
	HelperPid   int    `json:"helperPid,omitempty"`
	HelperStart string `json:"helperStart,omitempty"`
	// For the log (cli#4577): the reset's ID (#4576 PR 2 mints it; "" before), the worker's name and the agent tool
	// and version the parent ran under. Codes and names only.
	ResetID    string     `json:"resetId,omitempty"`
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
	client *orcaterm.Client
	clock  orca.TypeClock
	record func(resetStatus) error
	// log appends the attempt's entry and keeps an unmatched screen line apart (cli#4577); nil writes no log.
	log func(resetLogEntry, string) error
	now func() time.Time
}

// runClearHelperWith is the helper's whole job for one request: type the clear, then the trigger, each only at an
// idle empty prompt of the terminal the parent named, and record what became of it. It never pins, signals or ends
// an agent: a clear that did not start sends no trigger, and nothing is retried.
func runClearHelperWith(ctx context.Context, d clearHelperDeps, req clearRequest) resetStatus {
	st := resetStatus{Version: 1, SessionID: req.SessionID, Checkpoint: req.Checkpoint, StartedAt: req.StartedAt}
	entry := newResetLogEntry(req.StartedAt, req.WorkerName, req.SessionID, req.Checkpoint, req.ResetID, req.Agent)
	unmatched := ""
	// finish records the outcome and the step it reached; the log entry says the same, except that a clear whose
	// recovery line never went through is not_recovered there, with the helper's outcome as the reason (cli#4577).
	finish := func(outcome, code, step string) resetStatus {
		st.Outcome, st.OrcaCode, st.Step, st.FinishedAt = outcome, code, step, d.now()
		if d.record != nil {
			_ = d.record(st) // a record that cannot be written leaves the request in place: --status says pending
		}
		if d.log != nil {
			entry.Step, entry.Outcome, entry.OrcaCode, entry.FinishedAt = step, outcome, optionalCode(code), st.FinishedAt
			if step == stepRecoveryLine && outcome != resetTriggerUnconfirmed {
				entry.Outcome, entry.Reason = logNotRecovered, outcome
			}
			if step == stepRecoveryLine || step == stepRecovery {
				entry.Recovery = &resetRecovery{WaitedOn: recoveryWaitedOnScreen, Events: []string{}}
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
		case orca.TypeUnconfirmed:
			return finish(resetTriggerUnconfirmed, "", sendStep)
		}
		return finish(resetTimeout, "", waitStep)
	}
	// The clear needs only Orca's acceptance, as `orca terminal context reset` does: whether Orca reports a started
	// turn for a slash command is unobserved, and the trigger below (an ordinary prompt) is the line seen to start one.
	first := typeStep(ctx, d.client, orca.TypeStep{Handle: req.Handle, Worktree: req.Worktree, Text: orca.ClearCommandFor}, d.clock)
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
	// Let the agent finish clearing: its screen can still show the old idle prompt for a moment after the command
	// was accepted, and the trigger belongs in the fresh context, not the old one.
	if d.clock.Sleep != nil {
		_ = d.clock.Sleep(ctx, d.clock.Poll)
	}
	second := typeStep(ctx, d.client, orca.TypeStep{
		Handle: req.Handle, Worktree: req.Worktree, Incarnation: first.Incarnation, NeedTurn: true,
		AfterClear: true, // Claude Code's startup notices under its logo are chrome here, and in no other reader (cli#4576)
		Text:       func(string) (string, bool) { return clearTriggerText(), true },
	}, d.clock)
	if c, ok := logCall(stepRecoveryLine, second); ok {
		entry.Calls = append(entry.Calls, c)
	}
	if second.Outcome != orca.TypeSent {
		return stop(second, resetTriggerNotStarted, stepRecoveryLine, stepRecoveryLine)
	}
	if unconfirmed {
		return finish(resetClearUnconfirmed, "", stepRecovery) // clearReply says why; orcaCode stays Orca's own refusal code
	}
	return finish(resetCleared, "", stepRecovery)
}

// clearHelperDepsFor is the helper's real seams: Orca, the clock, and the record written under the binding's lock.
func clearHelperDepsFor(f *cmdutil.Factory, loc bindingLoc) clearHelperDeps {
	now := time.Now
	return clearHelperDeps{
		client: orca.NewTypingClient(f),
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
		record: recordClearResult(loc),
		log:    resetLogWriter(loc),
		now:    now,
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
	runClearHelperWith(ctx, clearHelperDepsFor(f, loc), req)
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
	typeStep = func(_ context.Context, _ *orcaterm.Client, s orca.TypeStep, _ orca.TypeClock) orca.TypeResult {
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
	req := clearRequest{Version: 1, SessionID: b.SessionID, WorkerID: b.WorkerID, Checkpoint: *d.Node, Handle: o.clearHandle, Worktree: worktree, StartedAt: o.now().UTC(),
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

// clearWorktree is this worktree's root with symlinks resolved, the path Orca must report for the terminal.
func clearWorktree(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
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
	d := resetStatusDTO{Outcome: st.Outcome, SessionID: str(st.SessionID), Checkpoint: str(st.Checkpoint), StartedAt: ts(st.StartedAt), FinishedAt: ts(st.FinishedAt), OrcaCode: str(st.OrcaCode),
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
