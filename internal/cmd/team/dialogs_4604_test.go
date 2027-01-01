package team

import (
	"strings"
	"testing"
)

// cli#4604: the sweep lists and sends the three dialog reasons the classifier now names, as themselves (the server's
// WorkerTerminalReason has them since hadron-server#9215), and never the screen text the status row carried locally.
func TestHealthReportsTheNamedDialogs4604(t *testing.T) {
	status := health3694Batch(
		health3694Row("Iris", "locked", "menu", "login_required"),
		health3694Row("Juno", "locked", "menu", "trust_folder"),
		health3694Row("Kai", "locked", "menu", "permission_prompt"),
	)
	out, n, sent, err := health1181RunFixture(t, health3694Stored("w1", "w2", "w3"), 0, true, health3694Registrations, status, `{"hostId":"own"}`)
	if err != nil || n != 1 {
		t.Fatalf("err %v writes %d out %s", err, n, out)
	}
	input, _ := sent["input"].(map[string]any)
	reports, _ := input["reports"].([]any)
	want := []string{"login_required", "trust_folder", "permission_prompt"}
	if len(reports) != len(want) {
		t.Fatalf("reports %v", reports)
	}
	for i, w := range want {
		row, _ := reports[i].(map[string]any)
		if row["status"] != "locked" || row["prompt"] != "menu" || row["reason"] != w {
			t.Errorf("row %d sent %v, want locked/menu/%s", i, row, w)
		}
		if !strings.Contains(out, `"reason":"`+w+`"`) && !strings.Contains(out, `"reason": "`+w+`"`) {
			t.Errorf("the sweep's output does not list %s: %s", w, out)
		}
	}
}
