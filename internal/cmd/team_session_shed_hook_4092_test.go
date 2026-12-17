package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hadron-cli#4092: a compaction hook runs the line the help shows. Where the
// server refuses a write that names no task, a line with no claim writes no
// checkpoint and still exits 0, so the published line must carry one.

const (
	hookReason4092 = "automatic checkpoint before compaction"
	hookLine4092   = `hadron team session shed --auto --transcript "$TRANSCRIPT" --authored-with none --authored-reason "` + hookReason4092 + `"`
)

func TestSessionShedHookLineSendsItsClaim(t *testing.T) {
	f, _ := testFactory(t)
	shed, _, err := NewRootCmd(f).Find([]string{"team", "session", "shed"})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(shed.Example, "\n") {
		if l = strings.TrimSpace(l); strings.Contains(l, "shed --auto") {
			lines = append(lines, l)
		}
	}
	if len(lines) != 1 || lines[0] != hookLine4092 {
		t.Fatalf("the help shows one hook line, with its claim:\n got %q\nwant %q", lines, hookLine4092)
	}
	if !strings.Contains(agenticUsage4092(t), hookLine4092) {
		t.Errorf("agentic-usage.md must show the same hook line: %s", hookLine4092)
	}

	bindWorktree(t)
	url, rig := shedServer(t, map[string]string{"RegisterSessionCheckpoint": `{"data":{"registerSessionCheckpoint":true}}`})
	transcript := filepath.Join(t.TempDir(), "transcript")
	if err := os.WriteFile(transcript, []byte("last turn\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Run exactly the published words; the host supplies $TRANSCRIPT.
	args := strings.Fields(strings.NewReplacer(`"$TRANSCRIPT"`, "TRANSCRIPT", `"`+hookReason4092+`"`, "REASON").Replace(
		strings.TrimPrefix(lines[0], "hadron team session shed ")))
	for i, a := range args {
		switch a {
		case "TRANSCRIPT":
			args[i] = transcript
		case "REASON":
			args[i] = hookReason4092
		}
	}
	if _, errOut, err := runShed(t, url, args...); err != nil || errOut != "" {
		t.Fatalf("the hook line: err=%v stderr=%q", err, errOut)
	}
	var sent struct {
		Input struct{ AuthoredWith json.RawMessage } `json:"input"`
	}
	if err := json.Unmarshal(rig.captured["CreateNode"], &sent); err != nil {
		t.Fatalf("no checkpoint node was sent: %v (calls %v)", err, rig.calls)
	}
	var claim map[string]any
	if err := json.Unmarshal(sent.Input.AuthoredWith, &claim); err != nil {
		t.Fatalf("no claim on the checkpoint write: %s", sent.Input.AuthoredWith)
	}
	if len(claim) != 2 || claim["task"] != "none" || claim["reason"] != hookReason4092 {
		t.Errorf("claim = %v, want task none and the reason, no revision", claim)
	}
}

// Whoever installs the hook reads the update order where they copy the line.
func TestSessionShedHookUpdateOrderIsStated(t *testing.T) {
	f, _ := testFactory(t)
	shed, _, err := NewRootCmd(f).Find([]string{"team", "session", "shed"})
	if err != nil {
		t.Fatal(err)
	}
	// Help carries no issue numbers (cli#2525), so it names the server floor as a date.
	for where, page := range map[string]struct{ text, floor string }{
		"help":             {shed.Long, "only where the server is from 2026-12-15 or later"},
		"agentic-usage.md": {agenticUsage4092(t), "only where the server has hadron-server#6623"},
	} {
		text := page.text
		flat := strings.Join(strings.Fields(text), " ")
		for _, want := range []string{
			"update the CLI first, then the hook",
			page.floor,
			"on a flag it does not know and writes nothing",
			"AUTHORING_ATTESTATION_MISSING",
		} {
			if !strings.Contains(flat, want) {
				t.Errorf("%s: missing %q", where, want)
			}
		}
	}
}

func agenticUsage4092(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("agentic/agentic-usage.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
