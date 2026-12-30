package team

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// hadron-cli#4142 (PR B): what the detached helper does with each way its two typings can end, and the record it
// leaves. The engine itself is pinned in internal/cmd/orca; here it is replaced.

func fakeTyping(t *testing.T, results ...orca.TypeResult) *[]orca.TypeStep {
	t.Helper()
	var steps []orca.TypeStep
	old := typeStep
	typeStep = func(_ context.Context, _ *orcaterm.Client, s orca.TypeStep, _ orca.TypeClock) orca.TypeResult {
		steps = append(steps, s)
		if len(steps) > len(results) {
			t.Errorf("a step was typed that no result was scripted for: %+v", s)
			return orca.TypeResult{Outcome: orca.TypeTimeout}
		}
		return results[len(steps)-1]
	}
	t.Cleanup(func() { typeStep = old })
	return &steps
}

func helperRun(t *testing.T) (resetStatus, *resetStatus) {
	t.Helper()
	var recorded resetStatus
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	d := clearHelperDeps{
		clock:  orca.TypeClock{Now: func() time.Time { return now }, Sleep: func(context.Context, time.Duration) error { return nil }, Poll: time.Second, Deadline: now.Add(time.Hour)},
		record: func(s resetStatus) error { recorded = s; return nil },
		now:    func() time.Time { return now },
	}
	req := clearRequest{Version: 1, SessionID: "sess-1", WorkerID: "wkr-1", Checkpoint: "hrn:node:x:y:checkpoints:2026-12-20-120000", Handle: "term_c", Worktree: "/w/claude", StartedAt: now}
	got := runClearHelperWith(context.Background(), d, req)
	return got, &recorded
}

func sent(inc string) orca.TypeResult {
	return orca.TypeResult{Outcome: orca.TypeSent, Family: "claude", Incarnation: inc}
}

func TestClearHelperClearsThenTriggersAndRecordsCleared4142(t *testing.T) {
	steps := fakeTyping(t, sent("inc-1"), sent("inc-1"))
	got, rec := helperRun(t)
	if got.Outcome != resetCleared || rec.Outcome != resetCleared {
		t.Fatalf("both lines typed is cleared: %+v / recorded %+v", got, *rec)
	}
	if rec.Version != 1 || rec.SessionID != "sess-1" || rec.Checkpoint == "" || rec.FinishedAt.IsZero() {
		t.Errorf("the record is versioned and names the session and checkpoint: %+v", *rec)
	}
	if len(*steps) != 2 {
		t.Fatalf("two typings, got %d", len(*steps))
	}
	first, second := (*steps)[0], (*steps)[1]
	if text, ok := first.Text("claude"); !ok || text != "/clear" {
		t.Errorf("the first line is the agent's clear command: %q %v", text, ok)
	}
	if text, ok := first.Text("codex"); !ok || text != "/new" {
		t.Errorf("codex clears with /new: %q %v", text, ok)
	}
	if text, ok := second.Text("claude"); !ok || text != clearTriggerText() {
		t.Errorf("the second line is the trigger: %q", text)
	}
	if first.Handle != "term_c" || second.Handle != "term_c" || first.Worktree != "/w/claude" {
		t.Errorf("both steps are for the handle and worktree the parent captured: %+v %+v", first, second)
	}
	if second.Incarnation != "inc-1" {
		t.Errorf("the trigger goes only to the process the clear went to: %q", second.Incarnation)
	}
	if first.NeedTurn || !second.NeedTurn {
		t.Errorf("the clear needs Orca's acceptance only (a slash command's turn is unobserved); the trigger must be seen to start a turn: %v %v", first.NeedTurn, second.NeedTurn)
	}
}

func TestClearHelperRecordsWhatStoppedIt4142(t *testing.T) {
	for name, c := range map[string]struct {
		results []orca.TypeResult
		want    string
		code    string
		steps   int
	}{
		"dialog before the clear":       {[]orca.TypeResult{{Outcome: orca.TypeBlockedDialog}}, resetBlockedDialog, "", 1},
		"clear not started, no trigger": {[]orca.TypeResult{{Outcome: orca.TypeNotStarted, OrcaCode: "terminal_busy"}}, resetClearNotStarted, "terminal_busy", 1},
		"trigger not started":           {[]orca.TypeResult{sent("i"), {Outcome: orca.TypeNotStarted, OrcaCode: "timeout"}}, resetTriggerNotStarted, "timeout", 2},
		"dialog after the clear":        {[]orca.TypeResult{sent("i"), {Outcome: orca.TypeBlockedDialog}}, resetBlockedDialog, "", 2},
		"terminal changed":              {[]orca.TypeResult{{Outcome: orca.TypeMismatch}}, resetTerminalMismatch, "", 1},
		"deadline":                      {[]orca.TypeResult{{Outcome: orca.TypeTimeout}}, resetTimeout, "", 1},
		"deadline with a draft":         {[]orca.TypeResult{{Outcome: orca.TypeDraft}}, resetDraft, "", 1},
	} {
		t.Run(name, func(t *testing.T) {
			steps := fakeTyping(t, c.results...)
			got, rec := helperRun(t)
			if got.Outcome != c.want || rec.Outcome != c.want || rec.OrcaCode != c.code {
				t.Fatalf("want %s (%q), got %+v, recorded %+v", c.want, c.code, got, *rec)
			}
			if len(*steps) != c.steps {
				t.Errorf("%d typings, want %d (a clear that did not start never sends the trigger)", len(*steps), c.steps)
			}
		})
	}
}

func TestClearTriggerTextOrderAndSize4142(t *testing.T) {
	text := clearTriggerText()
	boot, take := strings.Index(text, "session boot-prompt"), strings.Index(text, "session take-checkpoint")
	if boot < 0 || take < 0 || boot > take {
		t.Fatalf("the trigger names session boot-prompt before session take-checkpoint: %q", text)
	}
	if strings.ContainsAny(text, "\r\n") || len(text) > orcaterm.MaxSendTextBytes || !strings.HasPrefix(text, "[amalit reset]") {
		t.Fatalf("one short line, marked as the CLI's: %q", text)
	}
}

// The clear path never ends the agent: no signal, however the helper ends.
func TestClearHelperNeverEndsTheAgent4142(t *testing.T) {
	for _, r := range [][]orca.TypeResult{{sent("i"), sent("i")}, {{Outcome: orca.TypeNotStarted}}, {{Outcome: orca.TypeTimeout}}} {
		fakeTyping(t, r...)
		helperRun(t)
	}
}

func TestResetStatusRecordIsPrivateVersionedAndRoundTrips4142(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes")
	}
	loc := bindingLoc{dir: t.TempDir()}
	if st, _ := readResetStatus(loc); st.Outcome != resetNone {
		t.Fatalf("no record is none, got %+v", st)
	}
	req := clearRequest{Version: 1, SessionID: "s", Checkpoint: "c", Handle: "term_c", Worktree: "/w"}
	if err := writeClearRequest(loc, req); err != nil {
		t.Fatal(err)
	}
	if st, _ := readResetStatus(loc); st.Outcome != resetPending || st.SessionID != "s" {
		t.Fatalf("a request with no record is pending, got %+v", st)
	}
	in := resetStatus{Version: 1, SessionID: "s", Checkpoint: "c", StartedAt: time.Now().UTC(), FinishedAt: time.Now().UTC(), Outcome: resetCleared}
	if err := writeResetStatus(loc, in); err != nil {
		t.Fatal(err)
	}
	if err := removeClearRequest(loc); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(loc.dir, resetStatusFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the record is 0600: %v %v", info, err)
	}
	out, err := readResetStatus(loc)
	if err != nil || out.Outcome != resetCleared || out.Version != 1 || out.Checkpoint != "c" {
		t.Fatalf("round trip: %+v %v", out, err)
	}
	raw, _ := os.ReadFile(filepath.Join(loc.dir, resetStatusFile))
	var keys map[string]any
	_ = json.Unmarshal(raw, &keys)
	for k := range keys {
		switch k {
		case "version", "sessionId", "checkpoint", "startedAt", "finishedAt", "outcome", "orcaCode":
		default:
			t.Errorf("the record carries only its documented fields; found %q", k)
		}
	}
	if _, err := os.Stat(filepath.Join(loc.dir, resetRequestFile)); !os.IsNotExist(err) {
		t.Errorf("the request is gone once the record is written: %v", err)
	}
}

// The helper gives up after 15 minutes; the record's bound and --status's "pending" both rest on it.
func TestClearHelperDeadlineIsFifteenMinutes4142(t *testing.T) {
	if clearHelperDeadline != 15*time.Minute {
		t.Fatalf("the documented bound is 15 minutes, got %v", clearHelperDeadline)
	}
}

// ---- hadron-cli#4576: a lost reply is neither "not started" nor "cleared" ----

func TestALostReplyToTheClearGoesOnAndIsRecordedUnconfirmed4576(t *testing.T) {
	lost := orca.TypeResult{Outcome: orca.TypeUnconfirmed, Family: "claude", Incarnation: "inc-1", OrcaCode: "unparsable", Reply: "killed", Stages: []string{}, Elapsed: 15 * time.Second}
	steps := fakeTyping(t, lost, sent("inc-1"))
	got, rec := helperRun(t)
	if got.Outcome != resetClearUnconfirmed || rec.Outcome != resetClearUnconfirmed {
		t.Fatalf("want clear_unconfirmed, got %+v / recorded %+v", got, *rec)
	}
	if len(*steps) != 2 {
		t.Fatalf("the second step still runs, got %d typings", len(*steps))
	}
	second := (*steps)[1]
	if !second.NeedTurn || !second.AfterClear || second.Incarnation != "inc-1" {
		t.Errorf("the second step keeps its checks and reads the cleared screen: %+v", second)
	}
	if rec.ClearReply != "killed" || rec.ClearMs != 15000 || rec.OrcaCode != "" {
		t.Errorf("the record says how the call ended: %+v", *rec)
	}
}

// The second step after a lost reply is the same step: it stops where it stops after an accepted one.
func TestAfterALostReplyTheSecondStepStillStopsWhereItStopped4576(t *testing.T) {
	lost := orca.TypeResult{Outcome: orca.TypeUnconfirmed, Incarnation: "i", Reply: "malformed"}
	for name, c := range map[string]struct {
		second orca.TypeResult
		want   string
	}{
		"draft":    {orca.TypeResult{Outcome: orca.TypeDraft}, resetDraft},
		"dialog":   {orca.TypeResult{Outcome: orca.TypeBlockedDialog}, resetBlockedDialog},
		"deadline": {orca.TypeResult{Outcome: orca.TypeTimeout}, resetTimeout},
		"changed":  {orca.TypeResult{Outcome: orca.TypeMismatch}, resetTerminalMismatch},
	} {
		t.Run(name, func(t *testing.T) {
			fakeTyping(t, lost, c.second)
			if got, rec := helperRun(t); got.Outcome != c.want || rec.Outcome == resetCleared || rec.Outcome == resetClearUnconfirmed {
				t.Fatalf("want %s, got %+v", c.want, got)
			}
		})
	}
}

func TestAnExplicitRefusalAndAnExecFailureStillStopTheClear4576(t *testing.T) {
	for name, r := range map[string]orca.TypeResult{
		"refused":     {Outcome: orca.TypeNotStarted, OrcaCode: "terminal_busy", Reply: "refused"},
		"exec failed": {Outcome: orca.TypeNotStarted, OrcaCode: "unparsable", Reply: "exec_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			steps := fakeTyping(t, r)
			if got, _ := helperRun(t); got.Outcome != resetClearNotStarted || len(*steps) != 1 {
				t.Fatalf("%+v, %d typings", got, len(*steps))
			}
		})
	}
}

func TestACleanClearRecordsItsCallAndStaysCleared4576(t *testing.T) {
	ok := sent("inc-1")
	ok.Reply, ok.Stages, ok.Elapsed = "accepted", []string{"submitted"}, 2*time.Second+300*time.Millisecond
	fakeTyping(t, ok, sent("inc-1"))
	got, rec := helperRun(t)
	if got.Outcome != resetCleared || rec.ClearReply != "accepted" || rec.ClearMs != 2300 || len(rec.ClearStages) != 1 {
		t.Fatalf("%+v", *rec)
	}
}

// A lost reply to the recovery line is its own outcome: it may have been typed, so it is not "not started" and not retyped.
func TestALostReplyToTheRecoveryLineIsTriggerUnconfirmed4576(t *testing.T) {
	steps := fakeTyping(t, sent("inc-1"), orca.TypeResult{Outcome: orca.TypeUnconfirmed, Reply: "killed"})
	got, rec := helperRun(t)
	if got.Outcome != resetTriggerUnconfirmed || rec.Outcome != resetTriggerUnconfirmed || rec.OrcaCode != "" || len(*steps) != 2 {
		t.Fatalf("%+v / %+v, %d typings", got, *rec, len(*steps))
	}
}

func TestTheRecordKeepsOnlyStageNamesNeverText4576(t *testing.T) {
	got := safeStages([]string{"input_accepted", "turn_started", "Hello there, secret", "", strings.Repeat("a", 40), "a b", "x1"})
	if len(got) != 2 || got[0] != "input_accepted" || got[1] != "turn_started" {
		t.Fatalf("%q", got)
	}
	if n := len(safeStages([]string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"})); n != 8 {
		t.Errorf("at most eight, got %d", n)
	}
}

// What the status record keeps of the clear call's stages is filtered where it is written, not trusted.
func TestTheRecordOfTheClearCallFiltersItsStages4576(t *testing.T) {
	ok := sent("inc-1")
	ok.Reply, ok.Stages = "accepted", []string{"input_accepted", "Some text that is not a stage name"}
	fakeTyping(t, ok, sent("inc-1"))
	_, rec := helperRun(t)
	if len(rec.ClearStages) != 1 || rec.ClearStages[0] != "input_accepted" {
		t.Fatalf("%q", rec.ClearStages)
	}
}
