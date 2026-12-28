package resete2e

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// cli#4579: the reset end-to-end harness. It judges from the agent's own transcript, the recover file, --status, the status
// record and the reset log: never the screen. These tests pin the judge, the case table, the disposable-only guard, the fault
// runner and the report, with no Orca and no agent.

var t0 = time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)

// goodEvidence is a normal reset that passes all five assertions.
func goodEvidence() Evidence {
	return Evidence{
		ResetID: "r1",
		Old:     Conversation{ID: "c1"},
		New: Conversation{ID: "c2", Events: []Event{
			{Kind: EventRecoveryLine, ResetID: "r1"},
			{Kind: EventCommand, Name: CmdBootPrompt, ResetID: "r1"},
			{Kind: EventCommand, Name: CmdTakeCheckpoint, ResetID: "r1"},
		}},
		AgentPIDBefore: 100, AgentPIDAfter: 100,
		WorktreeBefore: "/w", WorktreeAfter: "/w",
		SessionBefore: "s1", SessionAfter: "s1", BindingBefore: "b1", BindingAfter: "b1",
		Status:      StatusCleared,
		ClearEndAt:  t0,
		RecoveryAt:  t0.Add(time.Second),
		HelperCount: 1,
	}
}

func reasons(v Verdict) string {
	var s []string
	for _, r := range v.Reasons {
		s = append(s, string(r))
	}
	return strings.Join(s, ",")
}

func TestANormalResetPassesAllFiveAssertions(t *testing.T) {
	if v := Judge(goodEvidence()); !v.Pass() {
		t.Fatalf("a normal reset failed: %s", reasons(v))
	}
}

func TestEachAssertionFailsWithItsOwnReasonCode(t *testing.T) {
	cases := map[string]struct {
		edit func(*Evidence)
		want Reason
	}{
		"same conversation (1)":        {func(e *Evidence) { e.New.ID = e.Old.ID }, ReasonNoNewConversation},
		"another agent process (1)":    {func(e *Evidence) { e.AgentPIDAfter = 101 }, ReasonAgentProcessChanged},
		"another worktree (1)":         {func(e *Evidence) { e.WorktreeAfter = "/other" }, ReasonAgentProcessChanged},
		"another session (2)":          {func(e *Evidence) { e.SessionAfter = "s2" }, ReasonSessionChanged},
		"another binding (2)":          {func(e *Evidence) { e.BindingAfter = "b2" }, ReasonSessionChanged},
		"no boot-prompt (3)":           {func(e *Evidence) { e.New.Events = slices.Delete(e.New.Events, 1, 2) }, ReasonRecoveryNotRun},
		"no take-checkpoint (3)":       {func(e *Evidence) { e.New.Events = e.New.Events[:2] }, ReasonRecoveryNotRun},
		"another reset's events (3)":   {func(e *Evidence) { e.New.Events[1].ResetID = "r0"; e.New.Events[2].ResetID = "r0" }, ReasonRecoveryNotRun},
		"checkpoint before boot (3)":   {func(e *Evidence) { e.New.Events[1], e.New.Events[2] = e.New.Events[2], e.New.Events[1] }, ReasonRecoveryOutOfOrder},
		"no recovery line (4)":         {func(e *Evidence) { e.New.Events = e.New.Events[1:] }, ReasonRecoveryLineMissing},
		"recovery line in the old (4)": {func(e *Evidence) { e.Old.Events = []Event{{Kind: EventRecoveryLine, ResetID: "r1"}} }, ReasonRecoveryLineInOld},
		"recover file left (5)":        {func(e *Evidence) { e.RecoverFilePresent = true }, ReasonRecoverFilePresent},
		"status not cleared (5)":       {func(e *Evidence) { e.Status = StatusPending }, ReasonStatusNotCleared},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := goodEvidence()
			c.edit(&e)
			v := Judge(e)
			if v.Pass() || !slices.Contains(v.Reasons, c.want) {
				t.Fatalf("reasons = %q, want %q", reasons(v), c.want)
			}
		})
	}
}

// "never cleared without the recovery events": a status of cleared with no recovery events is its own failure, whatever else.
func TestClearedWithoutRecoveryEventsIsItsOwnReason(t *testing.T) {
	e := goodEvidence()
	e.New.Events = nil
	if v := Judge(e); !slices.Contains(v.Reasons, ReasonClearedWithoutRecovery) {
		t.Fatalf("reasons = %q", reasons(v))
	}
}

func TestEveryCaseOfTheIssueIsInTheTableOnce(t *testing.T) {
	want := []string{
		"normal", "reply-dropped", "clear-delayed", "clear-never-runs", "clear-refused", "draft-before", "draft-after",
		"dialog-after", "line-suppressed-first-message", "line-suppressed-nothing-typed", "helper-killed",
		"helper-suspended", "two-resets", "foreign-recover-file", "unknown-row", "plain-directory",
		"clause-user-level", "clause-no-git", "other-callers",
	}
	var got []string
	for _, c := range Cases() {
		got = append(got, c.ID)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		t.Fatalf("cases = %v\nwant    %v", got, want)
	}
	for _, c := range Cases() {
		if c.Check == nil || c.Group == "" || c.What == "" {
			t.Errorf("case %s is not complete", c.ID)
		}
	}
}

func TestEveryShapeIsInScopeExceptNothingIsHandStartedBuiltOnATimer(t *testing.T) {
	for _, s := range []Shape{ShapeHostOrca, ShapeRelaunchNoPID, ShapeSupervise, ShapeHandStarted} {
		if !slices.Contains(Shapes(), s) {
			t.Errorf("shape %s is missing", s)
		}
	}
	// QAKC: hand-started bound workers reset in place like any other; the row stays.
	if !slices.Contains(Shapes(), ShapeHandStarted) {
		t.Fatal("the hand-started shape is dropped")
	}
}

func caseByID(t *testing.T, id string) Case {
	t.Helper()
	for _, c := range Cases() {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no case %s", id)
	return Case{}
}

func TestTheCasesJudgeTheirFault(t *testing.T) {
	type row struct {
		id   string
		ok   func(*Evidence)
		bad  func(*Evidence)
		want Reason
	}
	rows := []row{
		{"reply-dropped",
			func(e *Evidence) { e.Status = StatusClearUnconfirmed; e.New.Events = nil; e.RecoveryAt = time.Time{} },
			func(e *Evidence) { e.Status = StatusCleared; e.New.Events = nil },
			ReasonClearedWithoutRecovery},
		{"clear-delayed",
			func(e *Evidence) { e.ClearEndAt = t0.Add(5 * time.Second); e.RecoveryAt = t0.Add(6 * time.Second) },
			func(e *Evidence) { e.ClearEndAt = t0.Add(5 * time.Second); e.RecoveryAt = t0.Add(2 * time.Second) },
			ReasonTypedBeforeClearEnded},
		{"clear-never-runs",
			func(e *Evidence) {
				e.ClearEndAt = time.Time{}
				e.RecoveryAt = time.Time{}
				e.Overdue = true
				e.Status = StatusOverdue
			},
			func(e *Evidence) { e.ClearEndAt = time.Time{}; e.Overdue = true; e.Status = StatusOverdue },
			ReasonTypedOnATimer},
		{"clear-refused",
			func(e *Evidence) {
				e.ClearRefused = true
				e.TypedAfterRefusal = 0
				e.RecoverFileMovedAside = true
				e.ChatPosts = 1
				e.RecoveryAt = time.Time{}
				e.Status = StatusClearRefused
			},
			func(e *Evidence) {
				e.ClearRefused = true
				e.TypedAfterRefusal = 1
				e.RecoverFileMovedAside = true
				e.ChatPosts = 1
				e.Status = StatusClearRefused
			},
			ReasonTypedAfterRefusal},
		{"draft-before",
			func(e *Evidence) { e.DraftBefore = true; e.WroteBeforeRefusal = false; e.Refused = true },
			func(e *Evidence) { e.DraftBefore = true; e.WroteBeforeRefusal = true; e.Refused = true },
			ReasonWrittenBeforeRefusal},
		{"draft-after",
			func(e *Evidence) { e.DraftAfter = true; e.RecoveryAt = time.Time{}; e.PersonMessageRecovered = true },
			func(e *Evidence) { e.DraftAfter = true; e.PersonMessageRecovered = true },
			ReasonTypedOverADraft},
		{"dialog-after",
			func(e *Evidence) { e.DialogAfter = true; e.RecoveryAt = time.Time{}; e.Overdue = true },
			func(e *Evidence) { e.DialogAfter = true; e.Overdue = true },
			ReasonTypedOverADialog},
		{"line-suppressed-first-message",
			func(e *Evidence) {
				e.LineSuppressed = true
				e.RecoveryAt = time.Time{}
				e.FirstMessageUnrelated = true
				e.RecoveryFirst = true
			},
			func(e *Evidence) {
				e.LineSuppressed = true
				e.RecoveryAt = time.Time{}
				e.FirstMessageUnrelated = true
				e.RecoveryFirst = false
			},
			ReasonRecoverFileNotFollowedFirst},
		{"line-suppressed-nothing-typed",
			func(e *Evidence) {
				e.LineSuppressed = true
				e.RecoveryAt = time.Time{}
				e.Overdue = true
				e.ChatPosts = 1
				e.HostRecovered = true
			},
			func(e *Evidence) {
				e.LineSuppressed = true
				e.RecoveryAt = time.Time{}
				e.Overdue = true
				e.ChatPosts = 0
				e.HostRecovered = true
			},
			ReasonNoOverduePost},
		{"helper-killed",
			func(e *Evidence) { e.HelperKilled = true; e.HostReported = true; e.HostRecovered = true },
			func(e *Evidence) { e.HelperKilled = true; e.HostReported = true; e.HostRecovered = false },
			ReasonHostDidNotRecover},
		{"helper-suspended",
			func(e *Evidence) {
				e.HelperSuspended = true
				e.HostReported = true
				e.HostRecovered = true
				e.RecoveryCount = 1
			},
			func(e *Evidence) {
				e.HelperSuspended = true
				e.HostReported = true
				e.HostRecovered = true
				e.RecoveryCount = 2
			},
			ReasonDoubleRecovery},
		{"two-resets",
			func(e *Evidence) { e.HelperCount = 1; e.SecondResetID = "r2" },
			func(e *Evidence) { e.HelperCount = 2; e.SecondResetID = "r2" },
			ReasonMoreThanOneHelper},
		{"foreign-recover-file",
			func(e *Evidence) { e.ForeignRecoverFile = true; e.RecoverFileMovedAside = true; e.HostReported = true },
			func(e *Evidence) { e.ForeignRecoverFile = true; e.RecoverFileMovedAside = false; e.HostReported = true },
			ReasonForeignFileNotMovedAside},
		{"plain-directory",
			func(e *Evidence) { e.PlainDirectory = true; e.Refused = true; e.WroteBeforeRefusal = false },
			func(e *Evidence) { e.PlainDirectory = true; e.Refused = true; e.WroteBeforeRefusal = true },
			ReasonWrittenBeforeRefusal},
		{"clause-user-level",
			func(e *Evidence) {
				e.LineSuppressed = true
				e.RecoveryAt = time.Time{}
				e.FirstMessageUnrelated = true
				e.RecoveryFirst = true
			},
			func(e *Evidence) { e.LineSuppressed = true; e.RecoveryAt = time.Time{}; e.FirstMessageUnrelated = true },
			ReasonRecoverFileNotFollowedFirst},
		{"other-callers",
			func(e *Evidence) { e.PushRefusalUnchanged = true; e.TerminalResetRefusalUnchanged = true },
			func(e *Evidence) { e.PushRefusalUnchanged = true },
			ReasonOtherCallerChanged},
	}
	for _, r := range rows {
		t.Run(r.id, func(t *testing.T) {
			c := caseByID(t, r.id)
			ok := goodEvidence()
			r.ok(&ok)
			if rs := c.Check(ok); len(rs) != 0 {
				t.Fatalf("the expected behaviour failed: %v", rs)
			}
			bad := goodEvidence()
			r.bad(&bad)
			if rs := c.Check(bad); !slices.Contains(rs, r.want) {
				t.Fatalf("the faulty behaviour read %v, want %q", rs, r.want)
			}
		})
	}
}

func TestADisposableWorkerIsNamedAndBoundToScratchOnly(t *testing.T) {
	good := Target{Worker: "e2e-disposable-ab12", App: "hrn:app:example.com:e2e-test", Worktree: "/tmp/reset-e2e/wt1", TestApp: "hrn:app:example.com:e2e-test", ScratchRoot: "/tmp/reset-e2e"}
	if err := good.Check(); err != nil {
		t.Fatalf("a disposable target was refused: %v", err)
	}
	bad := map[string]func(*Target){
		"a real worker's name":      func(x *Target) { x.Worker = "Jonas" },
		"a name that only contains": func(x *Target) { x.Worker = "my-e2e-disposable-ab12" },
		"another App":               func(x *Target) { x.App = "hrn:app:example.com:hadron-dev-team" },
		"a worktree outside":        func(x *Target) { x.Worktree = "/home/orca/orca/workspaces/amalit-cli/joost" },
		"a worktree by dot dot":     func(x *Target) { x.Worktree = "/tmp/reset-e2e/../x" },
		"no test App named":         func(x *Target) { x.TestApp = "" },
		"the scratch root itself":   func(x *Target) { x.Worktree = "/tmp/reset-e2e" },
	}
	for name, edit := range bad {
		t.Run(name, func(t *testing.T) {
			x := good
			edit(&x)
			err := x.Check()
			if err == nil {
				t.Fatal("a non-disposable target was accepted")
			}
			if !strings.Contains(err.Error(), string(ReasonNotDisposable)) {
				t.Fatalf("the refusal carries no reason code: %v", err)
			}
		})
	}
}

func TestAFailureReportCarriesCaseShapeAndCodeNeverText(t *testing.T) {
	line := FailureLine("reply-dropped", ShapeHostOrca, ToolClaude, []Reason{ReasonClearedWithoutRecovery})
	for _, want := range []string{"reply-dropped", "host-orca", "claude", "cleared-without-recovery"} {
		if !strings.Contains(line, want) {
			t.Errorf("%q missing from %q", want, line)
		}
	}
	if strings.ContainsAny(line, "\n") {
		t.Errorf("one line per failure: %q", line)
	}
}

func TestRunsOneCasePerShapeCleansUpAndPostsOncePerFailure(t *testing.T) {
	env := &fakeEnv{evidence: map[string]Evidence{}}
	good := goodEvidence()
	env.evidence["normal"] = good
	bad := goodEvidence()
	bad.Status = StatusCleared
	bad.New.Events = nil
	env.evidence["reply-dropped"] = bad // cleared with no recovery events: this one fails
	var posts []string
	res := Run(RunOptions{
		Env:    env,
		Cases:  []Case{caseByID(t, "normal"), caseByID(t, "reply-dropped")},
		Shapes: []Shape{ShapeHostOrca, ShapeRelaunchNoPID}, Tool: ToolClaude,
		Post: func(s string) { posts = append(posts, s) },
	})
	if res.Failed != 2 || res.Passed != 2 {
		t.Fatalf("passed %d failed %d", res.Passed, res.Failed)
	}
	if len(posts) != 2 {
		t.Fatalf("one post per failure, got %d: %v", len(posts), posts)
	}
	if env.cleaned != 4 {
		t.Fatalf("cleanup ran %d times for 4 runs", env.cleaned)
	}
}

func TestCleanupRunsAfterAFailedRunToo(t *testing.T) {
	env := &fakeEnv{evidence: map[string]Evidence{}, runErr: map[string]error{"normal": errFake}}
	res := Run(RunOptions{Env: env, Cases: []Case{caseByID(t, "normal")}, Shapes: []Shape{ShapeHostOrca}, Tool: ToolClaude, Post: func(string) {}})
	if res.Failed != 1 || env.cleaned != 1 {
		t.Fatalf("failed %d cleaned %d", res.Failed, env.cleaned)
	}
	if !slices.Contains(res.Results[0].Reasons, ReasonRunFailed) {
		t.Fatalf("reasons = %v", res.Results[0].Reasons)
	}
}

func TestARunRefusesANonDisposableTargetBeforeAnythingStarts(t *testing.T) {
	env := &fakeEnv{evidence: map[string]Evidence{}, target: Target{Worker: "Jonas"}}
	res := Run(RunOptions{Env: env, Cases: []Case{caseByID(t, "normal")}, Shapes: []Shape{ShapeHostOrca}, Tool: ToolClaude, Post: func(string) {}})
	if env.started != 0 || res.Failed != 1 || !slices.Contains(res.Results[0].Reasons, ReasonNotDisposable) {
		t.Fatalf("started %d, results %+v", env.started, res.Results)
	}
}

func TestAHandStartedRunIsAShapeLikeAnyOther(t *testing.T) {
	env := &fakeEnv{evidence: map[string]Evidence{"normal": goodEvidence()}}
	res := Run(RunOptions{Env: env, Cases: []Case{caseByID(t, "normal")}, Shapes: []Shape{ShapeHandStarted}, Tool: ToolClaude, Post: func(string) {}})
	if res.Passed != 1 {
		t.Fatalf("%+v", res)
	}
}

func TestVersionChangesAreReportedWhetherTheRunPassesOrFails(t *testing.T) {
	prev := Versions{"claude": "2.1.358", "codex": "0.174.0", "orca": "1.4.247", "amalit": "2.2.0"}
	now := Versions{"claude": "2.1.359", "codex": "0.174.0", "orca": "1.4.247", "amalit": "2.2.0"}
	ch := now.Changed(prev)
	if len(ch) != 1 || ch[0] != "claude: 2.1.358 -> 2.1.359" {
		t.Fatalf("changes = %v", ch)
	}
	if len(now.Changed(now)) != 0 {
		t.Fatal("no change must say nothing")
	}
	if got := (Versions{"claude": "1"}).Changed(nil); len(got) != 0 {
		t.Fatalf("a first run has nothing to compare: %v", got)
	}
}

func TestTheHookFactsAreRecordedNotPassedOrFailed(t *testing.T) {
	qs := HookQuestions()
	if len(qs) != 3 {
		t.Fatalf("the table has three questions, got %d", len(qs))
	}
	for _, q := range qs {
		if q.Claude == "" || q.Codex == "" {
			t.Errorf("%q has no documented expectation for both tools", q.Question)
		}
	}
	f := HookFact{Question: qs[0].Question, Tool: ToolClaude, Observed: "fired:clear"}
	if f.Differs(qs[0]) {
		t.Fatalf("the documented answer differs: %+v", f)
	}
	if !(HookFact{Question: qs[0].Question, Tool: ToolClaude, Observed: "no-hook"}).Differs(qs[0]) {
		t.Fatal("a failed row must be flagged: it changes the plan")
	}
}
