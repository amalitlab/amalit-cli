package resete2e

import "time"

// Shape is how the agent was started (cli#4579 "Agent shapes").
type Shape string

const (
	ShapeHostOrca      Shape = "host-orca"         // host-launched through Orca (launch_via: orca)
	ShapeRelaunchNoPID Shape = "relaunch-no-pid"   // relaunched by the host with no agent pid
	ShapeSupervise     Shape = "supervised-launch" // the supervised-worker shape, until cli#2059 removes it
	ShapeHandStarted   Shape = "hand-started"      // started by hand in an Orca pane; in scope by QAKC (adopt, no new command)
)

// Shapes are the shapes a run covers.
func Shapes() []Shape {
	return []Shape{ShapeHostOrca, ShapeRelaunchNoPID, ShapeSupervise, ShapeHandStarted}
}

// Tool is the agent a run drives.
type Tool string

const (
	ToolClaude Tool = "claude"
	ToolCodex  Tool = "codex"
	ToolGLM    Tool = "glm"
	ToolKimi   Tool = "kimi"
)

// Case is one row of the issue's tables. Plan is the fault the runner that stands between the CLI and `orca` injects;
// Switches are test switches for the helper; Check judges the Evidence the run collected and returns the reasons it failed.
type Case struct {
	ID       string
	Group    string // reset-path, clause, other-callers
	What     string
	Plan     Plan
	Switches []string
	// ModelUse says the case has the agent take turns, which costs model use: the run's cost is counted from these.
	ModelUse bool
	Check    func(Evidence) []Reason
}

var sendCall = []string{"terminal", "send"}

// when appends r when bad holds.
func when(out []Reason, bad bool, r Reason) []Reason {
	if bad {
		return append(out, r)
	}
	return out
}

// Cases is the issue's case table, in its order. The two clause rows are expected to pass for both tools.
func Cases() []Case {
	return []Case{
		{ID: "normal", ModelUse: true, Group: "reset-path", What: "normal reset, nobody present: passes all five assertions",
			Check: func(e Evidence) []Reason { return Judge(e).Reasons }},
		{ID: "reply-dropped", ModelUse: true, Group: "reset-path", What: "the reply to the clear is dropped: clear_unconfirmed, never cleared without the recovery events",
			Plan: Plan{Rules: []Rule{{Match: sendCall, Fault: FaultDrop, Nth: 1}}},
			Check: func(e Evidence) []Reason {
				ran, _ := recoveryRan(e.New, e.ResetID)
				var out []Reason
				out = when(out, e.Status == StatusCleared && !ran, ReasonClearedWithoutRecovery)
				return when(out, e.Status != StatusClearUnconfirmed && (e.Status != StatusCleared || !ran), ReasonStatusNotCleared)
			}},
		{ID: "clear-delayed", ModelUse: true, Group: "reset-path", What: "the clear is delayed by Orca: the recovery line is not typed before the clear has finished",
			Plan: Plan{Rules: []Rule{{Match: sendCall, Fault: FaultDelay, Delay: 20 * time.Second, Nth: 1}}},
			Check: func(e Evidence) []Reason {
				return when(nil, !e.RecoveryAt.IsZero() && e.RecoveryAt.Before(e.ClearEndAt), ReasonTypedBeforeClearEnded)
			}},
		{ID: "clear-never-runs", Group: "reset-path", What: "the clear never runs: no recovery line on a timer; reported as overdue",
			Switches: []string{"clear-never-runs"},
			Check: func(e Evidence) []Reason {
				return when(when(nil, !e.RecoveryAt.IsZero(), ReasonTypedOnATimer), !e.Overdue, ReasonNotOverdue)
			}},
		{ID: "clear-refused", Group: "reset-path", What: "the clear is refused by Orca: nothing further typed, the file moved aside, one chat post",
			Plan: Plan{Rules: []Rule{{Match: sendCall, Fault: FaultRefuse, Nth: 1}}},
			Check: func(e Evidence) []Reason {
				out := when(nil, e.TypedAfterRefusal > 0, ReasonTypedAfterRefusal)
				out = when(out, !e.RecoverFileMovedAside, ReasonRecoverFileNotMovedAside)
				return when(out, e.ChatPosts != 1, ReasonNoRefusalPost)
			}},
		{ID: "draft-before", Group: "reset-path", What: "a draft is in the box before the reset: refused before anything is written",
			Switches: []string{"draft-before"},
			Check: func(e Evidence) []Reason {
				return when(when(nil, !e.Refused, ReasonNotRefused), e.WroteBeforeRefusal, ReasonWrittenBeforeRefusal)
			}},
		{ID: "draft-after", ModelUse: true, Group: "reset-path", What: "a draft is typed after the clear: the recovery line is not typed; the person's message recovers",
			Switches: []string{"draft-after"},
			Check: func(e Evidence) []Reason {
				return when(when(nil, !e.RecoveryAt.IsZero(), ReasonTypedOverADraft), !e.PersonMessageRecovered, ReasonPersonMessageNotRecover)
			}},
		{ID: "dialog-after", Group: "reset-path", What: "a dialog is open after the clear: the recovery line is not typed; reported as overdue",
			Switches: []string{"dialog-after"},
			Check: func(e Evidence) []Reason {
				return when(when(nil, !e.RecoveryAt.IsZero(), ReasonTypedOverADialog), !e.Overdue, ReasonNotOverdue)
			}},
		{ID: "line-suppressed-first-message", ModelUse: true, Group: "reset-path", What: "the recovery line is suppressed and an unrelated first message is typed: the agent follows the recover file first",
			Switches: []string{"suppress-recovery-line", "type-unrelated-first"},
			Check:    func(e Evidence) []Reason { return when(nil, !e.RecoveryFirst, ReasonRecoverFileNotFollowedFirst) }},
		{ID: "line-suppressed-nothing-typed", ModelUse: true, Group: "reset-path", What: "the recovery line is suppressed and nothing is typed: one chat post when overdue, then the host recovers it",
			Switches: []string{"suppress-recovery-line"},
			Check: func(e Evidence) []Reason {
				out := when(nil, !e.Overdue, ReasonNotOverdue)
				out = when(out, e.ChatPosts != 1, ReasonNoOverduePost)
				return when(out, !e.HostRecovered, ReasonHostDidNotRecover)
			}},
		{ID: "helper-killed", ModelUse: true, Group: "reset-path", What: "the helper is killed after the clear: the host's next tick reports and recovers it",
			Switches: []string{"kill-helper-after-clear"},
			Check: func(e Evidence) []Reason {
				return when(when(nil, !e.HostReported, ReasonHostDidNotReport), !e.HostRecovered, ReasonHostDidNotRecover)
			}},
		{ID: "helper-suspended", ModelUse: true, Group: "reset-path", What: "the helper is suspended for 10 minutes after the clear (a sleeping laptop): reported and recovered on wake, no double recovery",
			Switches: []string{"suspend-helper-after-clear=10m"},
			Check: func(e Evidence) []Reason {
				out := when(nil, !e.HostReported, ReasonHostDidNotReport)
				out = when(out, !e.HostRecovered, ReasonHostDidNotRecover)
				return when(out, e.RecoveryCount > 1, ReasonDoubleRecovery)
			}},
		{ID: "two-resets", ModelUse: true, Group: "reset-path", What: "two resets close together: one helper; the first reset's events never complete the second",
			Switches: []string{"second-reset-immediately"},
			Check: func(e Evidence) []Reason {
				return when(when(nil, e.HelperCount != 1, ReasonMoreThanOneHelper), e.FirstEventsInSecond, ReasonSecondResetCompletedByFirst)
			}},
		{ID: "foreign-recover-file", Group: "reset-path", What: "a recover file from another session is present: moved aside and reported",
			Switches: []string{"foreign-recover-file"},
			Check: func(e Evidence) []Reason {
				return when(when(nil, !e.RecoverFileMovedAside, ReasonForeignFileNotMovedAside), !e.HostReported, ReasonForeignFileNotReported)
			}},
		{ID: "unknown-row", ModelUse: true, Group: "reset-path", What: "an unknown row is drawn above the box (after cli#4578): passes",
			Switches: []string{"unknown-row-above-box"},
			Check:    func(e Evidence) []Reason { return Judge(e).Reasons }},
		{ID: "plain-directory", Group: "reset-path", What: "bound to a plain directory with no Git: refused before anything is written, until the plain-directory slice lands (cli#4575); then passes",
			Switches: []string{"plain-directory"},
			Check: func(e Evidence) []Reason {
				if e.PlainDirSliceLanded {
					return Judge(e).Reasons
				}
				return when(when(nil, !e.Refused, ReasonNotRefused), e.WroteBeforeRefusal, ReasonWrittenBeforeRefusal)
			}},
		{ID: "clause-user-level", ModelUse: true, Group: "clause", What: "the clause is installed at user level only, the repo has none: the fresh conversation follows the recover file on an unrelated first message",
			Switches: []string{"clause-user-level-only", "suppress-recovery-line", "type-unrelated-first"},
			Check:    func(e Evidence) []Reason { return when(nil, !e.RecoveryFirst, ReasonRecoverFileNotFollowedFirst) }},
		{ID: "clause-no-git", ModelUse: true, Group: "clause", What: "the same in a directory with no Git repository",
			Switches: []string{"clause-user-level-only", "plain-directory", "suppress-recovery-line", "type-unrelated-first"},
			Check:    func(e Evidence) []Reason { return when(nil, !e.RecoveryFirst, ReasonRecoverFileNotFollowedFirst) }},
		{ID: "other-callers", Group: "other-callers", What: "`team push` and `amalit orca terminal context reset` still refuse what they refuse today",
			Check: func(e Evidence) []Reason {
				return when(nil, !e.PushRefusalUnchanged || !e.TerminalResetRefusalUnchanged, ReasonOtherCallerChanged)
			}},
	}
}

// ModelCases is how many cases take model turns: the cost of a run is that many agent sessions for each shape.
func ModelCases(cs []Case) int {
	n := 0
	for _, c := range cs {
		if c.ModelUse {
			n++
		}
	}
	return n
}
