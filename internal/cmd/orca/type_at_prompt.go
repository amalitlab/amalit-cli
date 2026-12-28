package orca

import (
	"context"
	"path/filepath"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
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
	// TypeAlreadyThere: the text the step was to type is already on the screen (AlreadyShows), so it was not typed again.
	TypeAlreadyThere TypeOutcome = "already_typed"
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
	// The next four are for the recovery line after a clear (cli#4576); every other caller leaves them zero.
	//
	// Immediate types at once, with no idle reading: the clear before it was typed at a proven idle empty prompt and starts
	// no turn, and a line typed straight after /clear is the first prompt of the cleared context. Only the handle, the
	// worktree, the process and the other chats in the worktree are re-checked. Family must be set.
	Immediate bool
	// Family is the agent family an Immediate step types for (the one the step before it saw).
	Family string
	// AfterClear reads the screen as a just-cleared one (orcaterm.ClassifyAfterClear): startup notices under the logo are
	// chrome. Everything else that holds a typing back still does.
	AfterClear bool
	// AlreadyShows ends the step as TypeAlreadyThere when the screen's tail already shows the text.
	AlreadyShows func(tail []string) bool
	// WaitOutDialog waits (backing off to the deadline) while a menu or dialog is open, instead of stopping at once. Nothing
	// is ever typed into it; at the deadline the outcome is TypeBlockedDialog.
	WaitOutDialog bool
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
	Now   func() time.Time
	Sleep func(context.Context, time.Duration) error
	Poll  time.Duration
	// PollMax, when set, is what the poll backs off to: it doubles after each wait up to this (cli#4576).
	PollMax  time.Duration
	Deadline time.Time
}

// NewTypingClient is the Orca client a typing helper uses: list, read, wait and send, nothing else.
func NewTypingClient(f *cmdutil.Factory) *orcaterm.Client {
	return orcaterm.NewClient(orcaterm.Guard(defaultEnv(f).Orca))
}

// TypeAtEmptyPrompt waits for the terminal to be idle at an empty prompt, checks again on a fresh read, and types.
//
// Each look is a fresh list and screen. A look decides one of three things: type (the terminal shows an agent with
// a clear command, idle, nothing in its prompt box), stop (a dialog, or the handle is no longer this agent in this
// worktree and process), or wait (busy, a draft, a usage limit, a screen it cannot read). Waiting is bounded by the
// deadline; after it nothing is typed. The second look must find the same handle, worktree, process and family
// still ready; a terminal that is merely busy again goes back to waiting, one that changed stops.
func TypeAtEmptyPrompt(ctx context.Context, client *orcaterm.Client, s TypeStep, c TypeClock) TypeResult {
	res := TypeResult{Incarnation: s.Incarnation}
	if s.Immediate {
		return typeImmediately(ctx, client, s, res, c.Now())
	}
	sawDraft, sawDialog := false, false
	poll := c.Poll
	for {
		if ctx.Err() != nil || !c.Now().Before(c.Deadline) {
			res.Outcome = TypeTimeout
			switch {
			case sawDraft:
				res.Outcome = TypeDraft
			case sawDialog:
				res.Outcome = TypeBlockedDialog
			}
			return res
		}
		sawDraft, sawDialog = false, false
		first := lookAt(ctx, client, s, res.Incarnation, c.Now())
		if first.incarnation != "" {
			res.Incarnation = first.incarnation
		}
		if s.AlreadyShows != nil && first.tail != nil && s.AlreadyShows(first.tail) {
			res.Family, res.Outcome = first.family, TypeAlreadyThere
			return res
		}
		switch first.verdict {
		case lookStop:
			if first.outcome == TypeBlockedDialog && s.WaitOutDialog {
				sawDialog = true // waited out, never typed into
				break
			}
			res.Outcome = first.outcome
			return res
		case lookWait:
			sawDraft = first.draft
		case lookReady:
			second := lookAt(ctx, client, s, res.Incarnation, c.Now())
			switch {
			case second.verdict == lookStop && (second.outcome != TypeBlockedDialog || !s.WaitOutDialog):
				res.Outcome = second.outcome
				return res
			case second.verdict == lookReady && second.family == first.family:
				res.Family = first.family
				return typeNow(ctx, client, s, res)
			}
			// Busy or changed shape again between the two looks: back to waiting.
		}
		if err := c.Sleep(ctx, poll); err != nil {
			res.Outcome = TypeTimeout
			return res
		}
		if c.PollMax > poll {
			poll = min(poll*2, c.PollMax)
		}
	}
}

// typeImmediately is the recovery line right after the helper's own clear (cli#4576): no wait for an idle reading, no second
// look. It still stops at a changed handle, worktree, process or neighbour, and types nothing while the screen shows a
// running turn, a draft, a menu or a dialog; any of those, or a screen it cannot yet read, ends it as TypeNotStarted
// with nothing typed, and the caller's guarded step (which waits, bounded) takes over.
func typeImmediately(ctx context.Context, client *orcaterm.Client, s TypeStep, res TypeResult, now time.Time) TypeResult {
	look := lookAt(ctx, client, s, res.Incarnation, now)
	if look.incarnation != "" {
		res.Incarnation = look.incarnation
	}
	switch {
	case look.verdict == lookStop && look.outcome == TypeMismatch:
		res.Outcome = TypeMismatch
	case look.verdict == lookReady && s.Family != "" && look.family == s.Family:
		res.Family = look.family
		return typeNow(ctx, client, s, res)
	default:
		res.Outcome = TypeNotStarted
	}
	return res
}

type lookVerdict int

const (
	lookWait lookVerdict = iota
	lookReady
	lookStop
)

type lookResult struct {
	verdict     lookVerdict
	outcome     TypeOutcome // for lookStop
	family      string
	incarnation string
	draft       bool
	tail        []string // the screen's rows, for a step that asks AlreadyShows
}

// lookAt reads the terminal once: a fresh list for the handle (worktree and process must be the expected ones),
// then a fresh screen.
func lookAt(ctx context.Context, client *orcaterm.Client, s TypeStep, wantInc string, now time.Time) lookResult {
	terms, err := client.List(ctx)
	if err != nil {
		return lookResult{verdict: lookWait} // Orca not answering is not an answer; the deadline bounds it
	}
	t := terminalByHandle(terms, s.Handle)
	if t == nil || t.IncarnationID == "" || !samePath(t.WorktreePath, s.Worktree) || (wantInc != "" && t.IncarnationID != wantInc) {
		return lookResult{verdict: lookStop, outcome: TypeMismatch}
	}
	for _, other := range terms {
		if other.Handle != t.Handle && other.Connected && other.Identity() != "" && samePath(other.WorktreePath, s.Worktree) {
			// Another chat in this worktree: nothing the helper can prove says which one this reset belongs to.
			return lookResult{verdict: lookStop, outcome: TypeMismatch}
		}
	}
	sc := client.ReadScreen(ctx, t.Handle)
	p := probed{now: now}
	classify := orcaterm.Classify
	if s.AfterClear {
		classify = orcaterm.ClassifyAfterClear
	}
	p.read(*t, sc, classify(*t, sc, now))
	out := lookResult{incarnation: t.IncarnationID, family: p.family}
	if sc != nil {
		out.tail = sc.Tail
	}
	r := resetRefusal(p)
	if r == nil {
		out.verdict = lookReady
		return out
	}
	switch *r {
	case tp.MenuOrQuestion:
		out.verdict, out.outcome = lookStop, TypeBlockedDialog
	case tp.NoAgent, tp.BareShell:
		out.verdict, out.outcome = lookStop, TypeMismatch
	case tp.Draft:
		out.verdict, out.draft = lookWait, true
	default: // busy, a usage limit, a screen not yet readable
		out.verdict = lookWait
	}
	return out
}

// typeNow sends the step's text for the family the two looks agreed on.
func typeNow(ctx context.Context, client *orcaterm.Client, s TypeStep, res TypeResult) TypeResult {
	text, ok := s.Text(res.Family)
	if !ok {
		res.Outcome = TypeMismatch
		return res
	}
	rc := client.Send(ctx, s.Handle, text, orcaterm.SendOptions{})
	switch {
	case !rc.Accepted:
		res.Outcome, res.OrcaCode = TypeNotStarted, rc.ErrCode
	case s.NeedTurn && !rc.TurnStarted:
		res.Outcome = TypeNotStarted
	default:
		res.Outcome = TypeSent
	}
	return res
}

// samePath reports whether two paths name one directory; Orca and the caller may spell it through different
// symlinks (/tmp and /private/tmp on a Mac).
func samePath(a, b string) bool {
	if a == b {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}
