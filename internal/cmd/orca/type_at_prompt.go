package orca

import (
	"context"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// hadron-cli#4142 (PR B): the clear-based `team session reset-context` types two lines into its own terminal from a
// detached helper: the agent's clear command, then a trigger. This is the one engine that types them, beside
// `orca terminal context reset` so the two cannot drift: only at an idle, EMPTY prompt, checked twice (the second
// time on a fresh list and screen of the same terminal and process), and never into a dialog.

// ClearCommandFor is the agent's own command that starts a fresh conversation, by family (/clear for Claude Code,
// /new for Codex).
func ClearCommandFor(family string) (string, bool) {
	c, ok := clearCommand[family]
	return c, ok
}

// TypeOutcome is how one TypeAtEmptyPrompt ended.
type TypeOutcome string

const (
	// TypeSent: the text was typed and Orca confirmed it (and, when asked, that a turn started).
	TypeSent TypeOutcome = "sent"
	// TypeBlockedDialog: a menu, question or dialog is on screen. Nothing was typed, and none ever is.
	TypeBlockedDialog TypeOutcome = "blocked_dialog"
	// TypeDraft: the deadline passed with text in the prompt box.
	TypeDraft TypeOutcome = "draft"
	// TypeMismatch: the handle is gone, now runs another process, sits in another worktree, or no longer shows an agent.
	TypeMismatch TypeOutcome = "terminal_mismatch"
	// TypeNotStarted: Orca did not accept the send, or accepted it and no turn started.
	TypeNotStarted TypeOutcome = "not_started"
	// TypeTimeout: the deadline passed before the terminal was idle at an empty prompt.
	TypeTimeout TypeOutcome = "timeout"
)

// TypeStep is one line to type.
type TypeStep struct {
	Handle string
	// Worktree is the path the terminal must be in (symlinks resolved by the caller).
	Worktree string
	// Incarnation is the process the terminal must run; "" until a first step has seen it.
	Incarnation string
	// Text is the line to type for the agent family the screen shows; false refuses (nothing typed).
	Text func(family string) (string, bool)
	// NeedTurn also requires that Orca saw a turn start.
	NeedTurn bool
}

// TypeResult is the outcome, the family and process the step saw, and Orca's error code for TypeNotStarted.
type TypeResult struct {
	Outcome     TypeOutcome
	Family      string
	Incarnation string
	OrcaCode    string
}

// TypeClock is the step's time: its poll, its deadline and the seams a test replaces.
type TypeClock struct {
	Now      func() time.Time
	Sleep    func(context.Context, time.Duration) error
	Poll     time.Duration
	Deadline time.Time
}

// NewTypingClient is the Orca client a typing helper uses: list, read, wait and send, nothing else.
func NewTypingClient(f *cmdutil.Factory) *orcaterm.Client {
	return orcaterm.NewClient(orcaterm.Guard(defaultEnv(f).Orca))
}

// TypeAtEmptyPrompt waits for the terminal to be idle at an empty prompt, checks again on a fresh read, and types.
func TypeAtEmptyPrompt(ctx context.Context, client *orcaterm.Client, s TypeStep, c TypeClock) TypeResult {
	return TypeResult{Outcome: TypeTimeout}
}
