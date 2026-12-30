package team

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// amalit-cli#4577: every reset and every refusal leaves one log entry beside the binding that says which step it
// reached and why; the screen line the classifier could not match is kept apart, never in the log.

const unmatchedRow4577 = "XYZZY a row nobody taught the classifier"

// helperLogRun runs the helper against scripted typings with a real binding directory, and returns the log entries
// and the unmatched rows it left there.
func helperLogRun(t *testing.T, req clearRequest, results ...orca.TypeResult) (resetStatus, []resetLogEntry, []unmatchedRow) {
	t.Helper()
	fakeTyping(t, results...)
	loc := bindingLoc{dir: t.TempDir()}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	d := clearHelperDeps{
		clock:  orca.TypeClock{Now: func() time.Time { return now }, Sleep: func(context.Context, time.Duration) error { return nil }, Poll: time.Second, Deadline: now.Add(time.Hour)},
		record: func(resetStatus) error { return nil },
		log:    resetLogWriter(loc),
		now:    func() time.Time { return now },
	}
	if req.Version == 0 {
		req = clearRequest{Version: 1, SessionID: "sess-1", WorkerID: "wkr-1", WorkerName: "Jonas", Checkpoint: "ckpt", Handle: "term_c", Worktree: "/w/c", StartedAt: now,
			Agent: resetAgent{Tool: "claude-code", Version: "2.1.358"}}
	}
	st := runClearHelperWith(context.Background(), d, req)
	return st, readLogFile(t, loc.dir), readUnmatchedFile(t, loc.dir)
}

func readLogFile(t *testing.T, dir string) []resetLogEntry {
	t.Helper()
	entries, _, err := readResetLog(dir)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	return entries
}

func readUnmatchedFile(t *testing.T, dir string) []unmatchedRow {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, resetUnmatchedFile))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var rows []unmatchedRow
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r unmatchedRow
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			rows = append(rows, r)
		}
	}
	return rows
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func intp(n int) *int { return &n }

func TestResetLogEntryForEachWayTheHelperEnds4577(t *testing.T) {
	accepted := func(inc string) orca.TypeResult {
		return orca.TypeResult{Outcome: orca.TypeSent, Family: "claude", Incarnation: inc, Reply: orcaterm.ReplyAccepted, Stages: []string{"accepted", "turn_started"}, Elapsed: ms(2100), ExitCode: intp(0)}
	}
	killed := orca.TypeResult{Outcome: orca.TypeUnconfirmed, Family: "claude", Incarnation: "inc-1", Reply: orcaterm.ReplyKilled, Elapsed: ms(75000)}
	refused := orca.TypeResult{Outcome: orca.TypeNotStarted, Family: "claude", Incarnation: "inc-1", Reply: orcaterm.ReplyRefused, OrcaCode: "terminal_busy", Elapsed: ms(300), ExitCode: intp(1)}
	for name, c := range map[string]struct {
		results         []orca.TypeResult
		step, outcome   string
		reason, code    string
		calls           int
		recoveryWaitsOn string
	}{
		"cleared":                      {[]orca.TypeResult{accepted("inc-1"), accepted("inc-1")}, stepRecovery, resetCleared, "", "", 2, "screen"},
		"clear reply killed":           {[]orca.TypeResult{killed, accepted("inc-1")}, stepRecovery, resetClearUnconfirmed, "", "", 2, "screen"},
		"clear refused by Orca":        {[]orca.TypeResult{refused}, stepClear, resetClearNotStarted, "", "terminal_busy", 1, ""},
		"never idle before the clear":  {[]orca.TypeResult{{Outcome: orca.TypeTimeout}}, stepTurnEnd, resetTimeout, "", "", 0, ""},
		"a dialog before the clear":    {[]orca.TypeResult{{Outcome: orca.TypeBlockedDialog}}, stepTurnEnd, resetBlockedDialog, "", "", 0, ""},
		"cleared, never recovered":     {[]orca.TypeResult{accepted("inc-1"), {Outcome: orca.TypeTimeout, Incarnation: "inc-1"}}, stepRecoveryLine, logNotRecovered, resetTimeout, "", 1, "screen"},
		"recovery line not started":    {[]orca.TypeResult{accepted("inc-1"), {Outcome: orca.TypeNotStarted, Reply: orcaterm.ReplyAccepted, Elapsed: ms(900), ExitCode: intp(0)}}, stepRecoveryLine, logNotRecovered, resetTriggerNotStarted, "", 2, "screen"},
		"recovery line reply was lost": {[]orca.TypeResult{accepted("inc-1"), {Outcome: orca.TypeUnconfirmed, Reply: orcaterm.ReplyMalformed, Elapsed: ms(400)}}, stepRecoveryLine, resetTriggerUnconfirmed, "", "", 2, "screen"},
	} {
		t.Run(name, func(t *testing.T) {
			st, entries, _ := helperLogRun(t, clearRequest{}, c.results...)
			if len(entries) != 1 {
				t.Fatalf("one attempt, one entry: %d", len(entries))
			}
			e := entries[0]
			if e.Step != c.step || e.Outcome != c.outcome || e.Reason != c.reason || e.OrcaCode != c.code {
				t.Fatalf("entry step=%q outcome=%q reason=%q code=%q, want %q %q %q %q", e.Step, e.Outcome, e.Reason, e.OrcaCode, c.step, c.outcome, c.reason, c.code)
			}
			if st.Step != c.step {
				t.Errorf("the status record names the same step: %q", st.Step)
			}
			if len(e.Calls) != c.calls {
				t.Fatalf("calls %+v, want %d", e.Calls, c.calls)
			}
			if c.recoveryWaitsOn == "" && e.Recovery != nil || c.recoveryWaitsOn != "" && (e.Recovery == nil || e.Recovery.WaitedOn != c.recoveryWaitsOn || e.Recovery.Events == nil) {
				t.Errorf("recovery %+v, want waitedOn %q", e.Recovery, c.recoveryWaitsOn)
			}
			if e.Version != 1 || e.Worker != "Jonas" || e.SessionID != "sess-1" || e.Checkpoint != "ckpt" || e.StartedAt.IsZero() || e.FinishedAt.IsZero() {
				t.Errorf("the entry names the attempt: %+v", e)
			}
			if e.Agent.Tool != "claude-code" || e.Agent.Version != "2.1.358" || e.CLI == "" || e.SessionHook {
				t.Errorf("agent, CLI and hook: %+v %q %v", e.Agent, e.CLI, e.SessionHook)
			}
		})
	}
}

// An orca call killed at its timeout is said as killed, with how long it ran and no exit code (it never exited).
func TestResetLogSaysAKilledCallWithItsDuration4577(t *testing.T) {
	killed := orca.TypeResult{Outcome: orca.TypeUnconfirmed, Family: "claude", Incarnation: "inc-1", Reply: orcaterm.ReplyKilled, Elapsed: ms(75000)}
	_, entries, _ := helperLogRun(t, clearRequest{}, killed, orca.TypeResult{Outcome: orca.TypeSent, Reply: orcaterm.ReplyAccepted, Stages: []string{"accepted"}, Elapsed: ms(1200), ExitCode: intp(0)})
	c := entries[0].Calls[0]
	if c.Step != stepClear || c.Class != orcaterm.ReplyKilled || c.Ms != 75000 || c.ExitCode != nil {
		t.Fatalf("the clear's call: %+v", c)
	}
	r := entries[0].Calls[1]
	if r.Step != stepRecoveryLine || r.Class != orcaterm.ReplyAccepted || r.ExitCode == nil || *r.ExitCode != 0 || r.Ms != 1200 || len(r.Stages) != 1 {
		t.Fatalf("the recovery line's call: %+v", r)
	}
}

// The reset ID is carried when the request has one (#4576 PR 2), and is empty before it: no migration.
func TestResetLogEntryWithAndWithoutTheResetID4577(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, id := range []string{"", "r-01a2"} {
		req := clearRequest{Version: 1, SessionID: "sess-1", ResetID: id, Checkpoint: "ckpt", Handle: "term_c", Worktree: "/w/c", StartedAt: now}
		_, entries, _ := helperLogRun(t, req, orca.TypeResult{Outcome: orca.TypeTimeout})
		if len(entries) != 1 || entries[0].ResetID != id {
			t.Fatalf("resetId %q: %+v", id, entries)
		}
		raw, _ := json.Marshal(entries[0])
		if !strings.Contains(string(raw), `"resetId":"`+id+`"`) {
			t.Errorf("resetId is always present in the line, empty before IDs: %s", raw)
		}
	}
}

// The line a screen check could not match goes to its own file; the entry only says a line was kept.
func TestResetLogKeepsTheUnmatchedRowApart4577(t *testing.T) {
	_, entries, rows := helperLogRun(t, clearRequest{}, orca.TypeResult{Outcome: orca.TypeTimeout, Unmatched: unmatchedRow4577})
	if len(entries) != 1 || !entries[0].UnmatchedKept {
		t.Fatalf("the entry says a line was kept: %+v", entries)
	}
	raw, _ := json.Marshal(entries[0])
	if strings.Contains(string(raw), "XYZZY") {
		t.Fatalf("the log never holds the row: %s", raw)
	}
	if len(rows) != 1 || rows[0].Row != unmatchedRow4577 || rows[0].At.IsZero() {
		t.Fatalf("the row is in its own file: %+v", rows)
	}
}

// The age bound on its own: with far fewer than resetLogMaxEntries, an entry past 90 days is cut and one inside it
// stays (the count bound cannot be what removes it here).
func TestResetLogCutsByAgeAlone4577(t *testing.T) {
	loc := bindingLoc{dir: t.TempDir()}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, age := range []time.Duration{91 * 24 * time.Hour, 89 * 24 * time.Hour, time.Hour} {
		e := resetLogEntry{Version: 1, StartedAt: now.Add(-age), Outcome: resetCleared, Step: stepRecovery}
		if err := appendResetLog(loc, e, "", now); err != nil {
			t.Fatal(err)
		}
	}
	entries := readLogFile(t, loc.dir)
	if len(entries) != 2 {
		t.Fatalf("the 91-day-old entry is cut and the other two stay: %d entries", len(entries))
	}
	for _, e := range entries {
		if now.Sub(e.StartedAt) > resetLogMaxAge {
			t.Errorf("an entry older than 90 days stayed: %v", e.StartedAt)
		}
	}
}

func TestResetLogAndUnmatchedFileAreBoundedAndPrivate4577(t *testing.T) {
	loc := bindingLoc{dir: t.TempDir()}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	old := resetLogEntry{Version: 1, StartedAt: now.Add(-91 * 24 * time.Hour), Outcome: resetCleared, Step: stepRecovery}
	if err := appendResetLog(loc, old, "", now); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 250; i++ {
		e := resetLogEntry{Version: 1, StartedAt: now.Add(time.Duration(i) * time.Minute), Outcome: resetTimeout, Step: stepTurnEnd, Checkpoint: "c" + strings.Repeat("x", i%3)}
		if err := appendResetLog(loc, e, "row "+string(rune('a'+i%26)), now); err != nil {
			t.Fatal(err)
		}
		if n := len(readLogFile(t, loc.dir)); n > resetLogMaxEntries {
			t.Fatalf("the log grew past its bound: %d entries after %d appends", n, i+1)
		}
	}
	entries := readLogFile(t, loc.dir)
	if len(entries) != resetLogMaxEntries {
		t.Fatalf("the newest %d are kept: %d", resetLogMaxEntries, len(entries))
	}
	for _, e := range entries {
		if e.StartedAt.Before(now.Add(-resetLogMaxAge)) {
			t.Fatalf("an entry older than 90 days stayed: %v", e.StartedAt)
		}
	}
	if !entries[len(entries)-1].StartedAt.Equal(now.Add(249 * time.Minute)) {
		t.Errorf("the newest is last: %v", entries[len(entries)-1].StartedAt)
	}
	if rows := readUnmatchedFile(t, loc.dir); len(rows) != resetUnmatchedMax {
		t.Fatalf("the newest %d rows are kept: %d", resetUnmatchedMax, len(rows))
	}
	// An old entry appended late is still cut by age.
	if err := appendResetLog(loc, old, "", now); err != nil {
		t.Fatal(err)
	}
	for _, e := range readLogFile(t, loc.dir) {
		if e.StartedAt.Equal(old.StartedAt) {
			t.Fatal("an entry older than the age bound is never kept")
		}
	}
	for _, name := range []string{resetLogFile, resetUnmatchedFile} {
		info, err := os.Stat(filepath.Join(loc.dir, name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode: %v %v", name, info, err)
		}
	}
}

// A line that does not parse is dropped at the next write, and does not stop the reader.
func TestResetLogSkipsALineThatDoesNotParse4577(t *testing.T) {
	loc := bindingLoc{dir: t.TempDir()}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	if err := os.WriteFile(filepath.Join(loc.dir, resetLogFile), []byte("{not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, skipped, err := readResetLog(loc.dir)
	if err != nil || len(entries) != 0 || skipped != 1 {
		t.Fatalf("entries %v skipped %d err %v", entries, skipped, err)
	}
	if err := appendResetLog(loc, resetLogEntry{Version: 1, StartedAt: now, Outcome: resetCleared, Step: stepRecovery}, "", now); err != nil {
		t.Fatal(err)
	}
	if entries, skipped, _ := readResetLog(loc.dir); len(entries) != 1 || skipped != 0 {
		t.Fatalf("after a write: entries %d skipped %d", len(entries), skipped)
	}
}

func TestResetAgentFromTheAgentsEnvironment4577(t *testing.T) {
	for in, want := range map[string]resetAgent{
		"claude-code_2-1-358_agent":      {Tool: "claude-code", Version: "2.1.358"},
		"codex_0-174-0_agent":            {Tool: "codex", Version: "0.174.0"},
		"claude-code_2-1-358-beta_agent": {Tool: "claude-code", Version: "2.1.358.beta"},
		"":                               {},
		"garbage":                        {},
		"tool with space_1-2_agent":      {},
		"claude-code_$(rm)_agent":        {},
	} {
		if got := resetAgentFrom(in); got != want {
			t.Errorf("%q: %+v, want %+v", in, got, want)
		}
	}
}
