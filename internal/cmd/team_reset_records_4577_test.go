package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

// amalit-cli#4577 acceptance: a refusal before anything is written leaves a log entry with its step and reason; the
// screen row the classifier could not match is kept in its own 0600 file and appears in no output and no --json;
// --status names the log and the step; `team host reset-report` counts what was staged and sends nothing.

const unknownRow4577 = "XYZZY a row under the prompt box nobody taught the classifier"

func stubUnrecognizedInput4577(t *testing.T) {
	t.Helper()
	reason := tp.Unrecognized
	t.Cleanup(team.SetOwnInputReaderForTest(func(context.Context, *cmdutil.Factory, string, string) (tp.InputResult, error) {
		return tp.InputResult{Contract: tp.InputContract, Input: tp.InputUnknown, Reason: &reason, Unmatched: unknownRow4577}, nil
	}))
}

func readJSONL4577(t *testing.T, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("a line of %s does not parse: %v", path, err)
		}
		out = append(out, m)
	}
	return out
}

func TestResetRefusalWithAnUnknownRowIsLoggedAndTheRowKeptApart4577(t *testing.T) {
	handStarted4142(t)
	stubUnrecognizedInput4577(t)
	t.Setenv("AI_AGENT", "claude-code_2-1-358_agent")
	url, rig := shedServer(t, nil)
	spy := &clearStart4142{}
	out, errOut, err := clearRun(t, url, spy, "--json")
	if err == nil || exitCodeFor(err) != exitcode.Conflict || !strings.Contains(err.Error(), "(unrecognized)") {
		t.Fatalf("an unknown screen refuses with exit 5: %v", err)
	}
	if len(rig.calls) != 0 || spy.calls != 0 {
		t.Fatalf("the refusal writes nothing to the server and starts nothing: %v %d", rig.calls, spy.calls)
	}
	dir := os.Getenv(team.GitDirEnv)
	entries := readJSONL4577(t, filepath.Join(dir, "hadron-team-reset-log.jsonl"))
	if len(entries) != 1 {
		t.Fatalf("one refusal, one entry: %v", entries)
	}
	e := entries[0]
	if e["step"] != "check" || e["outcome"] != "refused" || e["reason"] != "unrecognized" || e["unmatchedKept"] != true {
		t.Fatalf("the entry: %v", e)
	}
	if a, _ := e["agent"].(map[string]any); a["tool"] != "claude-code" || a["version"] != "2.1.358" {
		t.Errorf("the agent tool and version: %v", e["agent"])
	}
	rows := readJSONL4577(t, filepath.Join(dir, "hadron-team-reset-unmatched.jsonl"))
	if len(rows) != 1 || rows[0]["row"] != unknownRow4577 {
		t.Fatalf("the row is in its own file: %v", rows)
	}
	for _, name := range []string{"hadron-team-reset-log.jsonl", "hadron-team-reset-unmatched.jsonl"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s is 0600: %v %v", name, info, err)
		}
	}
	logRaw, _ := os.ReadFile(filepath.Join(dir, "hadron-team-reset-log.jsonl"))

	// --status, as text and as --json.
	statusOut := func(json bool) string {
		f, o := testFactory(t)
		args := []string{"team", "session", "reset-context", "--status", "--server", url}
		if json {
			args = append(args, "--json")
		}
		root := NewRootCmd(f)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("--status: %v", err)
		}
		return o.String()
	}
	statusJSON, statusText := statusOut(true), statusOut(false)

	// The host report, as text and as --json.
	t.Cleanup(team.SetResetReportWorktreesForTest(func(context.Context, string) ([]string, error) {
		return []string{filepath.Dir(dir)}, nil
	}))
	reportJSON, reportJSONErr, rerr := runReport4577(t, url, "--json")
	reportText, reportTextErr, rerr2 := runReport4577(t, url)
	if rerr != nil || rerr2 != nil {
		t.Fatalf("report: %v %v", rerr, rerr2)
	}

	for what, s := range map[string]string{
		"stdout": out, "stderr": errOut, "the error": err.Error(), "the log": string(logRaw),
		"--status --json": statusJSON, "--status": statusText, "reset-report --json": reportJSON, "reset-report": reportText,
		"reset-report --json's stderr": reportJSONErr, "reset-report's stderr": reportTextErr,
	} {
		if strings.Contains(s, "XYZZY") {
			t.Errorf("the unmatched row leaked into %s:\n%s", what, s)
		}
	}
}

func TestResetStatusNamesTheLogAndTheStep4577(t *testing.T) {
	bindWorktree(t)
	url, _ := shedServer(t, nil)
	dir := os.Getenv(team.GitDirEnv)
	now := time.Now().UTC().Format(time.RFC3339)
	rec := `{"version":1,"sessionId":"s","checkpoint":"c","startedAt":"` + now + `","finishedAt":"` + now + `","outcome":"timeout","step":"recovery_line"}`
	if err := os.WriteFile(filepath.Join(dir, "hadron-team-reset-status.json"), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "reset-context", "--status", "--json", "--server", url})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(out.String()), &d); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if d["outcome"] != "timeout" || d["step"] != "recovery_line" || d["logFile"] != filepath.Join(dir, "hadron-team-reset-log.jsonl") {
		t.Fatalf("--status --json: %v", d)
	}
	for _, k := range []string{"sessionId", "checkpoint", "startedAt", "finishedAt", "orcaCode", "clearReply", "clearStages", "clearMs"} {
		if _, ok := d[k]; !ok {
			t.Errorf("--status keeps its shape: %q is missing", k)
		}
	}
	f2, out2 := testFactory(t)
	root2 := NewRootCmd(f2)
	root2.SetArgs([]string{"team", "session", "reset-context", "--status", "--server", url})
	if err := root2.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out2.String(), "step: recovery_line") || !strings.Contains(out2.String(), "hadron-team-reset-log.jsonl") {
		t.Fatalf("--status text names the step and the log: %s", out2.String())
	}
}

// noNetwork4577 is a server that fails the test on any request: the report is read-only and sends nothing.
func noNetwork4577(t *testing.T) string {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "no request expected", http.StatusTeapot)
	}))
	t.Cleanup(func() {
		srv.Close()
		if n := hits.Load(); n != 0 {
			t.Errorf("the report made %d network request(s); it must make none", n)
		}
	})
	return srv.URL
}

func runReport4577(t *testing.T, url string, args ...string) (string, string, error) {
	t.Helper()
	f, out := testFactory(t)
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"team", "host", "reset-report", "--server", url}, args...))
	err := root.Execute()
	return out.String(), errOut.String(), err
}

// Twenty staged resets across two worktrees: the report's counts match what was staged, entries outside --since
// are left out, and no request leaves the machine.
func TestHostResetReportCountsWhatWasStaged4577(t *testing.T) {
	url := noNetwork4577(t)
	root := t.TempDir()
	now := time.Now().UTC()
	stage := []struct {
		tree, worker, outcome, step, agent, resetID string
		n                                           int
	}{
		{"wt-a", "Ada", "cleared", "recovery", "2.1.358", "", 7},
		{"wt-a", "Ada", "clear_unconfirmed", "recovery", "2.1.358", "", 2},
		{"wt-a", "Ada", "not_recovered", "recovery_line", "2.1.358", "r-1", 3},
		{"wt-b", "Bo", "refused", "check", "2.1.360", "", 4},
		{"wt-b", "Bo", "cleared", "recovery", "2.1.360", "r-2", 2},
		{"wt-b", "Bo", "clear_not_started", "clear", "2.1.360", "", 2},
	}
	var trees []string
	for _, s := range stage {
		gitDir := filepath.Join(root, s.tree, ".git")
		if err := os.MkdirAll(gitDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if len(trees) == 0 || trees[len(trees)-1] != filepath.Join(root, s.tree) {
			trees = append(trees, filepath.Join(root, s.tree))
		}
		for i := 0; i < s.n; i++ {
			if err := team.StageResetLogForTest(gitDir, team.StagedReset{Worker: s.worker, Outcome: s.outcome, Step: s.step, AgentTool: "claude-code", AgentVersion: s.agent, ResetID: s.resetID, At: now.Add(-time.Duration(i) * time.Hour)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	// One entry outside the window, which --since 7d leaves out.
	if err := team.StageResetLogForTest(filepath.Join(root, "wt-a", ".git"), team.StagedReset{Worker: "Ada", Outcome: "cleared", Step: "recovery", At: now.Add(-10 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(team.SetResetReportWorktreesForTest(func(context.Context, string) ([]string, error) { return trees, nil }))
	out, _, err := runReport4577(t, url, "--json", "--since", "7d")
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	var d struct {
		Entries     int            `json:"entries"`
		Worktrees   int            `json:"worktrees"`
		BeforeIDs   int            `json:"beforeIds"`
		Cleared     int            `json:"cleared"`
		ClearedRate float64        `json:"clearedRate"`
		ByOutcome   map[string]int `json:"byOutcome"`
		ByStep      map[string]int `json:"byStep"`
		ByAgent     map[string]int `json:"byAgent"`
		Workers     []struct {
			Worker  string `json:"worker"`
			Entries int    `json:"entries"`
			Cleared int    `json:"cleared"`
		} `json:"workers"`
		Unreadable []any `json:"unreadable"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if d.Entries != 20 || d.Worktrees != 2 || d.BeforeIDs != 15 || d.Cleared != 9 || d.ClearedRate != 0.45 {
		t.Fatalf("totals: %+v\n%s", d, out)
	}
	wantOutcome := map[string]int{"cleared": 9, "clear_unconfirmed": 2, "not_recovered": 3, "refused": 4, "clear_not_started": 2}
	wantStep := map[string]int{"recovery": 11, "recovery_line": 3, "check": 4, "clear": 2}
	wantAgent := map[string]int{"claude-code 2.1.358": 12, "claude-code 2.1.360": 8}
	for what, pair := range map[string][2]map[string]int{"outcome": {d.ByOutcome, wantOutcome}, "step": {d.ByStep, wantStep}, "agent": {d.ByAgent, wantAgent}} {
		got, want := pair[0], pair[1]
		if len(got) != len(want) {
			t.Errorf("by %s: %v, want %v", what, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("by %s %q: %d, want %d", what, k, got[k], v)
			}
		}
	}
	if len(d.Workers) != 2 || d.Workers[0].Worker != "Ada" || d.Workers[0].Entries != 12 || d.Workers[0].Cleared != 7 || d.Workers[1].Worker != "Bo" || d.Workers[1].Entries != 8 || d.Workers[1].Cleared != 2 {
		t.Fatalf("by worker: %+v", d.Workers)
	}
	if d.Unreadable == nil || len(d.Unreadable) != 0 {
		t.Fatalf("unreadable is [] when every log reads: %v", d.Unreadable)
	}
	if strings.Contains(out, root) {
		t.Errorf("the report prints names and codes, never paths:\n%s", out)
	}
	text, _, err := runReport4577(t, url, "--since", "7d")
	if err != nil || !strings.Contains(text, "cleared 9 of 20 (45%)") || !strings.Contains(text, "15 before reset IDs") {
		t.Fatalf("text report: %v\n%s", err, text)
	}
}

func TestHostResetReportRefusesABadSince4577(t *testing.T) {
	url := noNetwork4577(t)
	t.Cleanup(team.SetResetReportWorktreesForTest(func(context.Context, string) ([]string, error) { return nil, nil }))
	for _, bad := range []string{"0d", "-1d", "7x", "", "d"} {
		_, _, err := runReport4577(t, url, "--since", bad)
		if err == nil || exitCodeFor(err) != exitcode.Usage {
			t.Errorf("--since %q: %v", bad, err)
		}
	}
}
