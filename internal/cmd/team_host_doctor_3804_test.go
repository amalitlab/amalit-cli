package cmd

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmd/team"
)

// cli#3804: a process scan that failed is not a scan that found no poller. Doctor
// must not judge its own shell then, and report the poller's facts as FOUND.
func TestDoctorAFailedProcessScanIsUnknownNeverFound3804(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("doctor scans processes on Linux only")
	}
	newDoctorHost3236(t, true, "claude", "codex", "claude-glm", "claude-kimi")
	// A file where the process root should be: ReadDir fails, even as root.
	if err := os.WriteFile(team.DoctorProcRoot, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out, code, _ := doctor3236(t, nil, "--json")
	if code != 0 {
		t.Fatalf("exit %d, want 0: an unknown fact is not a missing one\n%s", code, out)
	}
	seen := 0
	for _, raw := range doctorJSON3236(t, out)["facts"].([]any) {
		f := raw.(map[string]any)
		if f["fact"] != "user bus" && f["fact"] != "orca daemon scope" {
			continue
		}
		seen++
		reason, _ := f["reason"].(string)
		if f["status"] != "UNKNOWN" || f["value"] != nil || !strings.Contains(reason, "running host pollers could not be looked for") {
			t.Errorf("%v: %v", f["fact"], f)
		}
	}
	if seen != 2 {
		t.Fatalf("saw %d of the two relaunch facts\n%s", seen, out)
	}
}

// A scan that succeeds and finds no poller still judges this shell.
func TestDoctorAnEmptyProcessScanJudgesThisShell3804(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("doctor scans processes on Linux only")
	}
	newDoctorHost3236(t, true, "claude", "codex", "claude-glm", "claude-kimi")
	if err := os.MkdirAll(team.DoctorProcRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	out, _, _ := doctor3236(t, nil)
	if !strings.Contains(out, "user bus: found, in this shell (no host poller of this user is running)") {
		t.Errorf("%s", out)
	}
}
