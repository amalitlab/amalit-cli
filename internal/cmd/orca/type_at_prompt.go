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
	// TypeRefused: a Narrow step with NoWait read the box and was refused at once (TypeResult.Reason says why).
	TypeRefused TypeOutcome = "refused"
	// TypeUnconfirmed: the call's reply was lost (killed at its bound, or unreadable), so whether the text reached the terminal
	// is unknown (cli#4576). Only an explicit refusal says it did not, and that stays TypeNotStarted.
	TypeUnconfirmed TypeOutcome = "sent_unconfirmed"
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
	// Narrow reads the terminal as cli#4578 part 3 does (orcaterm.ReadForReset): the prompt box, the agent and the
	// terminal, nothing above the box. Only `team session reset-context` sets it; every other caller keeps the full
	// idle proof. A step that is not Narrow behaves exactly as before.
	Narrow bool
	// TurnEnded, for a Narrow step, says whether the agent's turn has ended from a source other than the screen (the
	// session hook's stamps): known=false means the source cannot settle it, and the screen's own idle proof then judges
	// the turn, as a step that is not Narrow does. When it says ended, a screen that shows the agent waiting for a
	// background subagent still holds. Ignored when not Narrow.
	TurnEnded func() (ended, known bool)
	// SkipTurn, for a Narrow step, asks no turn question: a fresh conversation with no prompt submitted has no turn
	// running, and the caller knows it from the session hook. Ignored when not Narrow.
	SkipTurn bool
	// NoWait, for a Narrow step, refuses at once on a box that holds a draft or a dialog, or a screen that is not
	// ready, instead of waiting for it to clear: used where nothing may be typed late (the recovery line).
	NoWait bool
	// AfterClear reads the screen as that of an agent the caller has just cleared (orcaterm.ClassifyAfterClear, cli#4576):
	// the startup notices Claude Code draws under its logo are chrome. Everything else that holds a typing back still does.
	AfterClear bool
}

// TypeResult is the outcome, the family and process the step saw, and Orca's error code for TypeNotStarted.
type TypeResult struct {
	Outcome     TypeOutcome
	Family      string
	Incarnation string
	OrcaCode    string
	// Reason is why a Narrow NoWait step was refused (an orcaterm.ResetReading), "" otherwise.
	Reason string
	// Reply is how the send's call ended (orcaterm.Reply*), its stages and how long it took; zero when nothing was sent.
	Reply   string
	Stages  []string
	Elapsed time.Duration
	// ExitCode is the send's `orca` exit status; nil when nothing was sent, or the call was killed or never ran (cli#4577).
	ExitCode *int
	// Unmatched is the last screen line that kept a look from reading idle (orcaterm.UnmatchedLine), "" when none did.
	// Screen text, for the reset's local record only (cli#4577).
	Unmatched string
}

// TypeClock is the step's time: its poll, its deadline and the seams a test replaces.
type TypeClock struct {
	Now      func() time.Time
	Sleep    func(context.Context, time.Duration) error
	Poll     time.Duration
	Deadline time.Time
}

// Terminals is the surface the typing engine reads and types through. *orcaterm.Client is one (Orca's terminals) and
// so is macterm.Port (Terminal.app and iTerm2 on a Mac with no Orca, cli#4431): the engine's checks before it types are the
// same for both.
type Terminals interface {
	List(ctx context.Context) ([]orcaterm.Terminal, error)
	ReadScreen(ctx context.Context, handle string) *orcaterm.Screen
	Send(ctx context.Context, handle, text string, o orcaterm.SendOptions) orcaterm.Receipt
}

// NewTypingClient is the Orca client a typing helper uses: list, read, wait and send, nothing else.
func NewTypingClient(f *cmdutil.Factory) *orcaterm.Client { return newTypingClient(defaultEnv(f)) }

func newTypingClient(env Env) *orcaterm.Client {
	return orcaterm.NewClient(orcaterm.Guard(env.sendRunner()))
}

// TypeAtEmptyPrompt waits for the terminal to be idle at an empty prompt, checks again on a fresh read, and types.
//
// Each look is a fresh list and screen. A look decides one of three things: type (the terminal shows an agent with
// a clear command, idle, nothing in its prompt box), stop (a dialog, or the handle is no longer this agent in this
// worktree and process), or wait (busy, a draft, a usage limit, a screen it cannot read). Waiting is bounded by the
// deadline; after it nothing is typed. The second look must find the same handle, worktree, process and family
// still ready; a terminal that is merely busy again goes back to waiting, one that changed stops.
func TypeAtEmptyPrompt(ctx context.Context, client Terminals, s TypeStep, c TypeClock) TypeResult {
	res := TypeResult{Incarnation: s.Incarnation}
	sawDraft := false
	for {
		if ctx.Err() != nil || !c.Now().Before(c.Deadline) {
			res.Outcome = TypeTimeout
			if sawDraft {
				res.Outcome = TypeDraft
			}
			return res
		}
		sawDraft = false
		first := lookAt(ctx, client, s, res.Incarnation, c.Now())
		if first.incarnation != "" {
			res.Incarnation = first.incarnation
		}
		if first.verdict == lookWait {
			res.Unmatched = first.unmatched // the latest look's line: a screen that moved on to busy clears it
		}
		switch first.verdict {
		case lookStop:
			res.Outcome, res.Reason, res.Unmatched = first.outcome, first.reason, first.unmatched
			return res
		case lookWait:
			sawDraft = first.draft
		case lookReady:
			second := lookAt(ctx, client, s, res.Incarnation, c.Now())
			switch {
			case second.verdict == lookStop:
				res.Outcome, res.Reason = second.outcome, second.reason
				return res
			case second.verdict == lookReady && second.family == first.family:
				res.Family = first.family
				return typeNow(ctx, client, s, res)
			}
			// Busy or changed shape again between the two looks: back to waiting.
		}
		if err := c.Sleep(ctx, c.Poll); err != nil {
			res.Outcome = TypeTimeout
			return res
		}
	}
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
	reason      string // a Narrow refusal's reading
	unmatched   string // the line an unrecognized screen could not place (cli#4577)
}

// lookAt reads the terminal once: a fresh list for the handle (worktree and process must be the expected ones),
// then a fresh screen.
func lookAt(ctx context.Context, client Terminals, s TypeStep, wantInc string, now time.Time) lookResult {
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
	if s.Narrow {
		return narrowLook(*t, sc, s, now)
	}
	p := probed{now: now}
	classify := orcaterm.Classify
	if s.AfterClear {
		classify = orcaterm.ClassifyAfterClear
	}
	p.read(*t, sc, classify(*t, sc, now))
	out := lookResult{incarnation: t.IncarnationID, family: p.family}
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
	case tp.Unrecognized:
		out.verdict, out.unmatched = lookWait, unmatchedOf(p)
	default: // busy, a usage limit, a screen not yet readable
		out.verdict = lookWait
	}
	return out
}

// typeNow sends the step's text for the family the two looks agreed on.
func typeNow(ctx context.Context, client Terminals, s TypeStep, res TypeResult) TypeResult {
	text, ok := s.Text(res.Family)
	if !ok {
		res.Outcome = TypeMismatch
		return res
	}
	rc := client.Send(ctx, s.Handle, text, orcaterm.SendOptions{})
	res.Reply, res.Stages, res.Elapsed, res.ExitCode = rc.Class, rc.Stages, rc.Elapsed, rc.ExitCode
	switch {
	case rc.ReplyLost():
		res.Outcome = TypeUnconfirmed // no Orca code: it never answered; Reply says how the call ended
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

// narrowLook is lookAt's reading for a Narrow step (cli#4578 part 3): the prompt box and the terminal, never the rows
// above the box. Where the turn has ended is the step's own question: the hook's stamps when it has them, else the
// screen's full idle proof (the unchanged resetRefusal).
func narrowLook(t orcaterm.Terminal, sc *orcaterm.Screen, s TypeStep, now time.Time) lookResult {
	family, r := orcaterm.ReadForReset(t, sc, now)
	out := lookResult{incarnation: t.IncarnationID, family: family, reason: string(r)}
	if r != orcaterm.ResetReady {
		out.reason = string(r)
		if r == orcaterm.ResetUnrecognized {
			// The line the reader could not place is kept for the log as in the full check (cli#4577).
			out.unmatched = orcaterm.UnmatchedLine(sc.Tail, family)
		}
		switch {
		case r == orcaterm.ResetNoAgent || r == orcaterm.ResetBareShell:
			out.verdict, out.outcome = lookStop, TypeMismatch
		case s.NoWait:
			out.verdict, out.outcome = lookStop, TypeRefused
		case r == orcaterm.ResetMenu:
			out.verdict, out.outcome = lookStop, TypeBlockedDialog
		case r == orcaterm.ResetDraft:
			out.verdict, out.draft = lookWait, true
		default:
			out.verdict = lookWait
		}
		return out
	}
	if s.SkipTurn {
		// No turn question at all (the recovery line, on the hook's signal): the box is the whole answer.
		out.verdict, out.reason = lookReady, ""
		return out
	}
	if s.TurnEnded != nil {
		if ended, known := s.TurnEnded(); known {
			if !ended {
				out.verdict = lookWait
				return out
			}
			// A stamp that says the turn stopped does not say a background subagent is done: a Stop can be stamped
			// while one still runs, and the clear would cut its work off. The screen's waiting row holds the reset
			// whatever the stamps say (cor:agt:070:01; #4572, #4574).
			if live, why := orcaterm.IdleProof(sc.Tail, family); live == orcaterm.Busy && why == orcaterm.WaitingForAgentReason {
				out.verdict, out.reason = lookWait, why
				return out
			}
			out.verdict, out.reason = lookReady, ""
			return out
		}
	}
	// The screen judges the turn: the unchanged full check.
	p := probed{now: now}
	p.read(t, sc, orcaterm.Classify(t, sc, now))
	if full := resetRefusal(p); full != nil {
		out.verdict = lookWait
		out.draft = *full == tp.Draft
		out.reason = string(*full)
		if *full == tp.Unrecognized {
			out.unmatched = unmatchedOf(p)
		}
		return out
	}
	out.verdict, out.reason = lookReady, ""
	return out
}
