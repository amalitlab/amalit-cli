//go:build !windows

package cmd

// The clear-based reset is not built for Windows (handStarted4142 is !windows), so its refusal test is not either.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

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
	if len(writesOnly(rig.calls)) != 0 || spy.calls != 0 {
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

// cli#4786 condition 4: the refusal says where the unreadable line is (a code, a row, a length) and never what it says.
func TestResetRefusalNamesTheUnreadLinesPlaceNotItsText4786(t *testing.T) {
	handStarted4142(t)
	reason := tp.Unrecognized
	t.Cleanup(team.SetOwnInputReaderForTest(func(context.Context, *cmdutil.Factory, string, string) (tp.InputResult, error) {
		return tp.InputResult{Contract: tp.InputContract, Input: tp.InputUnknown, Reason: &reason, Unmatched: unknownRow4577, UnmatchedWhere: "below_composer, row 2 from the bottom, 27 characters"}, nil
	}))
	t.Setenv("AI_AGENT", "claude-code_2-1-358_agent")
	url, _ := shedServer(t, nil)
	_, _, err := clearRun(t, url, &clearStart4142{}, "--json")
	if err == nil || exitCodeFor(err) != exitcode.Conflict {
		t.Fatalf("an unknown screen refuses with exit 5: %v", err)
	}
	if !strings.Contains(err.Error(), "below_composer, row 2 from the bottom, 27 characters") {
		t.Errorf("the refusal names where the line is: %v", err)
	}
	if strings.Contains(err.Error(), "XYZZY") || strings.Contains(err.Error(), "nobody taught") {
		t.Errorf("the refusal carries screen text: %v", err)
	}
}
