package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cli#4425: `host status` names every desired row this host's config disagrees with, while every agent is still
// running, so a mismatch shows up before an outage instead of during one.
func statusWithDesired4425(t *testing.T, desired string, args ...string) string {
	t.Helper()
	cfg := writeHostConfig(t, "    worktrees: [repo/iris]\n  dara:\n    family: codex\n    launch: [x]\n    worktrees: [repo/dara]\n")
	if err := os.WriteFile(filepath.Join(filepath.Dir(cfg), "hadron-host-state.json"), []byte(`{"created":{},"keep":{},"hostId":"h1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OperationName string `json:"operationName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.OperationName {
		case "HostRegistrations":
			_, _ = w.Write([]byte(`{"data":{"hostRegistrations":[{"hostId":"h1","label":"box1","pollIntervalSeconds":30,"registeredAt":"2026-12-24T00:00:00Z","refreshedAt":"2026-12-24T00:00:00Z","live":true,"workers":[
				{"workerId":"id-iris","worker":{"id":"id-iris","urn":"urn:iris","name":"iris","displayName":"iris"},"family":"claude","worktrees":["repo/iris"]},
				{"workerId":"id-dara","worker":{"id":"id-dara","urn":"urn:dara","name":"dara","displayName":"dara"},"family":"codex","worktrees":["repo/dara"]}]}]}}`))
		case "HostRelaunchSnapshot":
			_, _ = w.Write([]byte(desired))
		case "HostStatusLeaveAlone":
			_, _ = w.Write([]byte(`{"data":{"worker":{"id":"w","leaveAlone":false}}}`))
		default:
			t.Errorf("unexpected operation %s", req.OperationName)
		}
	}))
	t.Cleanup(srv.Close)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"team", "host", "status", "--config", cfg, "--server", srv.URL}, args...))
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

const desiredRows4425 = `{"data":{"myApp":{"id":"app1"},"hostDesiredState":{"hostId":"h1","sweepMode":"APPLY","workers":[
	{"workerId":"id-iris","family":"codex","lifecycle":"LONG_LIVED","desired":"RUNNING","reason":"LONG_LIVED","openSessionId":null,"worktrees":["repo/iris"]},
	{"workerId":"id-dara","family":"codex","lifecycle":"LONG_LIVED","desired":"RUNNING","reason":"LONG_LIVED","openSessionId":null,"worktrees":["repo/other"]},
	{"workerId":"id-ghost","family":"claude","lifecycle":"LONG_LIVED","desired":"RUNNING","reason":"LONG_LIVED","openSessionId":null,"worktrees":["repo/ghost"]}]}}}`

func TestHostStatusListsEveryMismatchedWorker4425(t *testing.T) {
	out := statusWithDesired4425(t, desiredRows4425, "--json")
	var d struct {
		Mismatches []struct {
			Worker, WorkerID, Code, Desired string
		} `json:"mismatches"`
		MismatchReadError *string `json:"mismatchReadError"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range d.Mismatches {
		got[m.WorkerID] = m.Code
	}
	want := map[string]string{"id-iris": "FAMILY_MISMATCH", "id-dara": "WORKTREE_MISMATCH", "id-ghost": "NOT_CONFIGURED"}
	if len(got) != 3 || got["id-iris"] != want["id-iris"] || got["id-dara"] != want["id-dara"] || got["id-ghost"] != want["id-ghost"] || d.MismatchReadError != nil {
		t.Fatalf("mismatches = %v err %v\n%s", got, d.MismatchReadError, out)
	}
	human := statusWithDesired4425(t, desiredRows4425)
	for _, w := range []string{"FAMILY_MISMATCH", "WORKTREE_MISMATCH", "NOT_CONFIGURED", "iris", "id-ghost"} {
		if !strings.Contains(human, w) {
			t.Errorf("human status lacks %q:\n%s", w, human)
		}
	}
}

func TestHostStatusWithNoMismatchSaysNoneAndKeepsTheShape4425(t *testing.T) {
	rows := `{"data":{"myApp":{"id":"app1"},"hostDesiredState":{"hostId":"h1","sweepMode":"APPLY","workers":[
		{"workerId":"id-iris","family":"claude","lifecycle":"LONG_LIVED","desired":"RUNNING","reason":"LONG_LIVED","openSessionId":null,"worktrees":["repo/iris"]}]}}}`
	out := statusWithDesired4425(t, rows, "--json")
	if !strings.Contains(out, `"mismatches": []`) {
		t.Fatalf("an empty list must be [], not null or absent:\n%s", out)
	}
}

// A desired state that cannot be read is said, never read as "no mismatches".
func TestHostStatusSaysWhenMismatchesCouldNotBeChecked4425(t *testing.T) {
	out := statusWithDesired4425(t, `{"errors":[{"message":"boom"}],"data":null}`, "--json")
	if !strings.Contains(out, `"mismatchReadError": "`) || !strings.Contains(out, `"mismatches": []`) {
		t.Fatalf("an unreadable desired state must be reported:\n%s", out)
	}
}

// With no registration to read identities from, the check is not run and status says so, never "no mismatches".
func TestHostStatusSaysWhenThereIsNoRegistrationToCheckAgainst4425(t *testing.T) {
	cfg := writeHostConfig(t, "    worktrees: [repo/iris]\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OperationName string `json:"operationName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if req.OperationName == "HostRegistrations" {
			_, _ = w.Write([]byte(`{"data":{"hostRegistrations":[]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"worker":{"id":"w","leaveAlone":false}}}`))
	}))
	defer srv.Close()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "host", "status", "--config", cfg, "--server", srv.URL, "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"mismatchReadError": "not checked: `) {
		t.Fatalf("a skipped check must be said:\n%s", out.String())
	}
}
