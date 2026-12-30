package team

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#4675: Orca's code is vetted where the reset records it and where --status reads it, so the log, the status
// file and `reset --status` (text and --json) share one checked value, and text that is not a code never reaches a
// screen. Real codes print as they always did.

const (
	path4675     = "/home/someone/secret-project/.env"
	sentence4675 = "the terminal said: please paste your token into this window now"
)

// run4675 runs the helper with Orca answering a refusal that carries code, and returns what it recorded in the
// status file, the log entry and the helper's own answer.
func run4675(t *testing.T, code string) (status resetStatus, entry resetLogEntry, got resetStatus) {
	t.Helper()
	fakeTyping(t, orca.TypeResult{Outcome: orca.TypeNotStarted, OrcaCode: code})
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	d := clearHelperDeps{
		clock:  orca.TypeClock{Now: func() time.Time { return now }, Sleep: func(context.Context, time.Duration) error { return nil }, Poll: time.Second, Deadline: now.Add(time.Hour)},
		record: func(s resetStatus) error { status = s; return nil },
		log:    func(e resetLogEntry, _ string) error { entry = e; return nil },
		now:    func() time.Time { return now },
	}
	req := clearRequest{Version: 1, SessionID: "sess-1", WorkerID: "wkr-1", Checkpoint: "hrn:node:x:y:checkpoints:2026-12-20-120000", Handle: "term_c", Worktree: "/w/claude", StartedAt: now}
	got = runClearHelperWith(context.Background(), d, req)
	return status, entry, got
}

func TestResetRecordsVetOrcaCodeOnWrite4675(t *testing.T) {
	for name, staged := range map[string]string{"a path": path4675, "a sentence": sentence4675, "too long": strings.Repeat("a", 49)} {
		t.Run(name, func(t *testing.T) {
			status, entry, got := run4675(t, staged)
			if status.OrcaCode != "unknown" || entry.OrcaCode != "unknown" || got.OrcaCode != "unknown" {
				t.Fatalf("status %q, log %q, answer %q: all three want unknown", status.OrcaCode, entry.OrcaCode, got.OrcaCode)
			}
			raw, _ := json.Marshal([]any{status, entry, got})
			if strings.Contains(string(raw), "secret-project") || strings.Contains(string(raw), "paste your token") {
				t.Errorf("the staged text reached a record: %s", raw)
			}
			// the rest of the record is as it was
			if status.Outcome != resetClearNotStarted || status.Step != entry.Step || entry.Outcome != resetClearNotStarted || status.SessionID != "sess-1" {
				t.Errorf("outcome, step and ids must not change: %+v / %+v", status, entry)
			}
		})
	}
}

func TestResetRecordsKeepARealOrcaCodeAndAnAbsentOne4675(t *testing.T) {
	for _, code := range []string{"terminal_busy", "Terminal-Busy.2", "A", strings.Repeat("a", 48), "timeout"} {
		status, entry, _ := run4675(t, code)
		if status.OrcaCode != code || entry.OrcaCode != code {
			t.Errorf("%q came out as status %q, log %q", code, status.OrcaCode, entry.OrcaCode)
		}
	}
	status, entry, _ := run4675(t, "")
	if status.OrcaCode != "" || entry.OrcaCode != "" {
		t.Errorf("no code stays no code, not unknown: %q %q", status.OrcaCode, entry.OrcaCode)
	}
}

// status4675 runs `reset --status` against a status file already on disk, as text and as --json.
func status4675(t *testing.T, orcaCode string) (text string, js map[string]any) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(GitDirEnv, dir)
	rec := map[string]any{"version": 1, "sessionId": "s", "checkpoint": "c", "outcome": resetClearNotStarted, "step": "clear", "orcaCode": orcaCode,
		"startedAt": "2026-12-20T12:00:00Z", "finishedAt": "2026-12-20T12:00:01Z"}
	raw, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(dir, resetStatusFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, asJSON := range []bool{false, true} {
		io, out, _ := output.Test()
		f := &cmdutil.Factory{IOStreams: io, JSON: asJSON}
		if err := printResetStatus(context.Background(), f); err != nil {
			t.Fatal(err)
		}
		if asJSON {
			if err := json.Unmarshal(out.Bytes(), &js); err != nil {
				t.Fatalf("%v: %s", err, out.String())
			}
		} else {
			text = out.String()
		}
	}
	return text, js
}

// A status file left on disk by an older CLI holds the raw value until the next reset: reading checks it too, so a fix
// of the write alone leaves this red.
func TestStatusVetsAnOrcaCodeAlreadyOnDisk4675(t *testing.T) {
	for name, staged := range map[string]string{"a path": path4675, "a sentence": sentence4675} {
		t.Run(name, func(t *testing.T) {
			text, js := status4675(t, staged)
			if !strings.Contains(text, "[orca: unknown]") || js["orcaCode"] != "unknown" {
				t.Fatalf("text %q, json %v: want unknown", text, js["orcaCode"])
			}
			if strings.Contains(text+js["orcaCode"].(string), "secret-project") || strings.Contains(text, "paste your token") {
				t.Errorf("the staged text reached the screen: %q", text)
			}
			if js["outcome"] != resetClearNotStarted || js["step"] != "clear" || js["sessionId"] != "s" {
				t.Errorf("the other fields do not change: %v", js)
			}
		})
	}
}

func TestStatusPrintsRealCodesUnchangedAndNoCodeAsBefore4675(t *testing.T) {
	for _, code := range []string{"terminal_busy", "Terminal-Busy.2", "ORCA_ERR.7"} {
		text, js := status4675(t, code)
		if !strings.Contains(text, "[orca: "+code+"]") || js["orcaCode"] != code {
			t.Errorf("%q: text %q json %v", code, text, js["orcaCode"])
		}
	}
	text, js := status4675(t, "")
	if strings.Contains(text, "[orca:") {
		t.Errorf("no code, no [orca: …]: %q", text)
	}
	if v, present := js["orcaCode"]; !present || v != nil {
		t.Errorf("--json keeps today's empty value (null): %v present=%v", v, present)
	}
}
