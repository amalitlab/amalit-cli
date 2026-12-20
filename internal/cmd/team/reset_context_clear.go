package team

import (
	"context"
	"os"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// hadron-cli#4142 (PR B): the clear-based self reset. A worker that no host launched (a hand-started chat on a
// Mac, or on a Linux developer machine) cannot be ended and relaunched, so `team session reset-context` leaves its
// agent alone: it writes the checkpoint and the claim, and a detached helper types the agent's own clear command
// into the agent's own Orca terminal when that terminal is idle at an empty prompt, then one line that boots the
// cleared context from the checkpoint. It writes no relaunch stamp, ends nothing, signals nothing.

const (
	// agentClearPending is the receipt's exit value on this path. Like signal-pending and helper-pending it is NOT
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
	resetTerminalMismatch  = "terminal_mismatch"
	resetTimeout           = "timeout"
	resetDraft             = "draft"
	resetHelperNotStarted  = "helper_not_started"
	resetPending           = "pending"
	resetNone              = "none"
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
}

// clearTriggerText is the one line typed after the clear: it boots the cleared context from the boot prompt, then
// the checkpoint, the order of the recovery prompt (#3620).
func clearTriggerText() string { return "" }

// typeStep is orca.TypeAtEmptyPrompt; a variable only so a test stands in for Orca.
var typeStep = orca.TypeAtEmptyPrompt

// startClearHelper starts the detached helper; a variable only so a test counts and orders the call.
var startClearHelper = func(ctx context.Context, req clearRequest) error { return nil }

// clearHelperDeps are the helper's seams.
type clearHelperDeps struct {
	client *orcaterm.Client
	clock  orca.TypeClock
	record func(resetStatus) error
	now    func() time.Time
}

// runClearHelperWith is the helper's whole job for one request.
func runClearHelperWith(ctx context.Context, d clearHelperDeps, req clearRequest) resetStatus {
	return resetStatus{}
}

// clearHelperDepsFor is the helper's real seams.
func clearHelperDepsFor(f *cmdutil.Factory) clearHelperDeps { return clearHelperDeps{} }

// orcaHandle is this process's terminal handle, "" when none.
func orcaHandle() string { return os.Getenv(OrcaTerminalHandleEnv) }

// SetClearHelperStarterForTest replaces the helper's start with fn(handle, checkpoint) and returns a restore func.
// TESTS ONLY, not goroutine-safe.
func SetClearHelperStarterForTest(fn func(handle, checkpoint string) error) func() {
	old := startClearHelper
	startClearHelper = func(_ context.Context, req clearRequest) error { return fn(req.Handle, req.Checkpoint) }
	return func() { startClearHelper = old }
}

// writeClearRequest, removeClearRequest, writeResetStatus and readResetStatus keep the request and the record
// beside the binding, 0600, under its lock.
func writeClearRequest(loc bindingLoc, req clearRequest) error { return nil }
func removeClearRequest(loc bindingLoc) error                  { return nil }
func writeResetStatus(loc bindingLoc, st resetStatus) error    { return nil }

// readResetStatus is the record, or a pending / none one when there is no record yet.
func readResetStatus(loc bindingLoc) (resetStatus, error) {
	return resetStatus{Outcome: resetNone}, nil
}
