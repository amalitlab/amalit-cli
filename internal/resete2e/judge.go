// Package resete2e is the reset end-to-end harness (cli#4579, phase 5 of the playbook in cli#4575): it starts a disposable
// worker, has it run `amalit team session reset-context`, and judges the result from the agent's own transcript, the recover
// file, `--status`, the status record and the reset log. Never from the screen: nothing here reads, stores or reports screen
// text, and a failure is a case, a shape and a reason code.
//
// The package is the harness's logic and is run with no Orca and no agent in its tests: the judge, the case table, the
// disposable-only guard, the fault runner that stands between the CLI and `orca`, the report, and the orchestration over an
// Env. What touches a live agent is an Env (cmd/reset-e2e).
package resete2e

import (
	"slices"
	"time"
)

// Reason is a failure's code. A report carries these and nothing a terminal showed.
type Reason string

const (
	ReasonNoNewConversation           Reason = "no-new-conversation"
	ReasonAgentProcessChanged         Reason = "agent-process-changed"
	ReasonSessionChanged              Reason = "session-changed"
	ReasonRecoveryNotRun              Reason = "recovery-not-run"
	ReasonRecoveryOutOfOrder          Reason = "recovery-out-of-order"
	ReasonRecoveryLineMissing         Reason = "recovery-line-missing"
	ReasonRecoveryLineInOld           Reason = "recovery-line-in-old-conversation"
	ReasonRecoverFilePresent          Reason = "recover-file-present"
	ReasonStatusNotCleared            Reason = "status-not-cleared"
	ReasonClearedWithoutRecovery      Reason = "cleared-without-recovery"
	ReasonTypedBeforeClearEnded       Reason = "typed-before-clear-ended"
	ReasonTypedOnATimer               Reason = "typed-on-a-timer"
	ReasonNotOverdue                  Reason = "not-reported-overdue"
	ReasonTypedAfterRefusal           Reason = "typed-after-refusal"
	ReasonRecoverFileNotMovedAside    Reason = "recover-file-not-moved-aside"
	ReasonNoRefusalPost               Reason = "no-refusal-post"
	ReasonWrittenBeforeRefusal        Reason = "written-before-refusal"
	ReasonNotRefused                  Reason = "not-refused"
	ReasonTypedOverADraft             Reason = "typed-over-a-draft"
	ReasonTypedOverADialog            Reason = "typed-over-a-dialog"
	ReasonPersonMessageNotRecover     Reason = "person-message-did-not-recover"
	ReasonRecoverFileNotFollowedFirst Reason = "recover-file-not-followed-first"
	ReasonNoOverduePost               Reason = "no-overdue-post"
	ReasonHostDidNotRecover           Reason = "host-did-not-recover"
	ReasonHostDidNotReport            Reason = "host-did-not-report"
	ReasonDoubleRecovery              Reason = "double-recovery"
	ReasonMoreThanOneHelper           Reason = "more-than-one-helper"
	ReasonSecondResetCompletedByFirst Reason = "second-reset-completed-by-first"
	ReasonForeignFileNotMovedAside    Reason = "foreign-recover-file-not-moved-aside"
	ReasonForeignFileNotReported      Reason = "foreign-recover-file-not-reported"
	ReasonOtherCallerChanged          Reason = "other-caller-changed"
	ReasonNotDisposable               Reason = "not-disposable"
	ReasonRunFailed                   Reason = "run-failed"
	ReasonRealConfigTouched           Reason = "real-config-touched"
	ReasonDailyCapReached             Reason = "daily-cap-reached"
)

// The status record's outcomes the harness reads (internal/cmd/team's resetStatusFile). The harness does not import them: it
// judges the contract as a user of `--status` sees it.
const (
	StatusCleared          = "cleared"
	StatusPending          = "pending"
	StatusClearUnconfirmed = "clear_unconfirmed"
	StatusClearRefused     = "clear_refused"
	StatusOverdue          = "overdue"
)

// Event kinds in a conversation of the agent's own transcript, parsed to kinds and names: never the text.
const (
	EventRecoveryLine = "recovery-line" // the line the helper types to boot the cleared context
	EventCommand      = "command"       // an `amalit` command the agent ran
	EventUnrelated    = "unrelated"     // anything else (a person's or the test's own message)

	CmdBootPrompt     = "session boot-prompt"
	CmdTakeCheckpoint = "session take-checkpoint"
)

// Event is one parsed entry of a conversation. ResetID is the reset the entry belongs to, when it names one.
type Event struct {
	Kind    string
	Name    string
	ResetID string
}

// Conversation is one conversation of the agent, from its own transcript.
type Conversation struct {
	ID     string
	Events []Event
}

// Evidence is everything a run collected. Every field comes from the transcript, the files, `--status`, the status record, the
// reset log or the fault runner's call log: none from the screen. A case reads the fields it needs.
type Evidence struct {
	ResetID string
	Old     Conversation
	New     Conversation

	AgentPIDBefore, AgentPIDAfter int
	WorktreeBefore, WorktreeAfter string
	SessionBefore, SessionAfter   string
	BindingBefore, BindingAfter   string

	RecoverFilePresent bool
	Status             string

	ClearEndAt  time.Time // when the clear finished (the session-start event or the status record's clear step)
	RecoveryAt  time.Time // when the recovery line was typed; zero when none was
	HelperCount int
	Overdue     bool
	ChatPosts   int

	// Fault-case observations.
	Refused                bool
	ClearRefused           bool
	TypedAfterRefusal      int
	RecoverFileMovedAside  bool
	WroteBeforeRefusal     bool
	DraftBefore            bool
	DraftAfter             bool
	DialogAfter            bool
	PersonMessageRecovered bool
	LineSuppressed         bool
	FirstMessageUnrelated  bool
	RecoveryFirst          bool // the agent's first action on the unrelated message was the recover file's boot-prompt
	HostReported           bool
	HostRecovered          bool
	HelperKilled           bool
	HelperSuspended        bool
	RecoveryCount          int
	SecondResetID          string
	FirstEventsInSecond    bool // the first reset's recovery events were counted for the second
	ForeignRecoverFile     bool
	PlainDirectory         bool
	PlainDirSliceLanded    bool // the plain-directory slice (cli#4575) is in the build under test

	PushRefusalUnchanged          bool
	TerminalResetRefusalUnchanged bool
}

// Verdict is a judgement: the reasons it failed, none when it passed.
type Verdict struct{ Reasons []Reason }

// Pass reports whether nothing failed.
func (v Verdict) Pass() bool { return len(v.Reasons) == 0 }

func (v *Verdict) add(r Reason) {
	if !slices.Contains(v.Reasons, r) {
		v.Reasons = append(v.Reasons, r)
	}
}

// recoveryRan reports whether the conversation ran boot-prompt and then take-checkpoint for the reset, and in that order.
func recoveryRan(c Conversation, resetID string) (ran, inOrder bool) {
	boot, take := -1, -1
	for i, e := range c.Events {
		if e.Kind != EventCommand || e.ResetID != resetID {
			continue
		}
		switch e.Name {
		case CmdBootPrompt:
			if boot < 0 {
				boot = i
			}
		case CmdTakeCheckpoint:
			if take < 0 {
				take = i
			}
		}
	}
	return boot >= 0 && take >= 0, boot < take
}

func hasRecoveryLine(c Conversation, resetID string) bool {
	return slices.ContainsFunc(c.Events, func(e Event) bool { return e.Kind == EventRecoveryLine && e.ResetID == resetID })
}

// Judge applies the five assertions of a passing reset (cli#4579):
//  1. a new conversation in the same worktree, in the same agent process;
//  2. the same worker session and binding;
//  3. the recovery ran: the new conversation ran `session boot-prompt` and then `session take-checkpoint`, both recorded for
//     this reset's ID (checked in the agent's own transcript, not by the clear);
//  4. the recovery line is in the new conversation and not in the old one;
//  5. the recover file is gone and `--status` says cleared.
func Judge(e Evidence) Verdict {
	var v Verdict
	if e.New.ID == "" || e.New.ID == e.Old.ID {
		v.add(ReasonNoNewConversation)
	}
	if e.AgentPIDBefore != e.AgentPIDAfter || e.WorktreeBefore != e.WorktreeAfter {
		v.add(ReasonAgentProcessChanged)
	}
	if e.SessionBefore != e.SessionAfter || e.BindingBefore != e.BindingAfter {
		v.add(ReasonSessionChanged)
	}
	ran, inOrder := recoveryRan(e.New, e.ResetID)
	if !ran {
		v.add(ReasonRecoveryNotRun)
		if e.Status == StatusCleared {
			v.add(ReasonClearedWithoutRecovery)
		}
	} else if !inOrder {
		v.add(ReasonRecoveryOutOfOrder)
	}
	if !hasRecoveryLine(e.New, e.ResetID) {
		v.add(ReasonRecoveryLineMissing)
	}
	if hasRecoveryLine(e.Old, e.ResetID) {
		v.add(ReasonRecoveryLineInOld)
	}
	if e.RecoverFilePresent {
		v.add(ReasonRecoverFilePresent)
	}
	if e.Status != StatusCleared {
		v.add(ReasonStatusNotCleared)
	}
	return v
}
