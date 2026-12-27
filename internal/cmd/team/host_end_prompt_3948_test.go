package team

import (
	"encoding/json"
	"runtime"
	"slices"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// hadron-cli#3948: the platform wiring gives worker.end the terminal client its built-in prompt types through;
// without it every platform end would report "not typed".
func TestThePlatformWiringEnablesTheBuiltInEndPrompt3948(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the platform path is Linux-only")
	}
	cfg := &hostpoller.Config{StateFile: t.TempDir() + "/state.json", Delivery: hostpoller.DeliveryConfig{OrcaBin: "/usr/bin/orca"}}
	p := hostpoller.New(cfg, nil, nil, &hostpoller.State{}, "", func(hostpoller.Event) {})
	if p.EndPromptEnabled() {
		t.Fatal("not enabled before the wiring")
	}
	if err := wirePlatformOrca(p, cfg, &hostServer{}, hostpoller.AssignmentProfiles{Get: p.Current}); err != nil {
		t.Fatalf("the platform wiring failed: %v", err)
	}
	if !p.EndPromptEnabled() {
		t.Fatal("wirePlatformOrca must enable the built-in end prompt")
	}
}

// Both desired-state documents carry the lifecycle into the poller's row (the stop decision reads it).
func TestBothDesiredStateDocumentsCarryTheLifecycleIntoTheRow3948(t *testing.T) {
	const row = `{"workerId":"w1","family":"claude","lifecycle":"SHORT_LIVED","desired":"STOPPED","reason":"NO_OPEN_TASK","openSessionId":null,"worktrees":["r/w1"]}`
	var wide gen.HostRelaunchSnapshotResponse
	if err := json.Unmarshal([]byte(`{"myApp":{"id":"a"},"hostDesiredState":{"hostId":"h","sweepMode":"APPLY","workers":[`+row+`]}}`), &wide); err != nil {
		t.Fatal(err)
	}
	var one gen.HostRelaunchWorkerResponse
	if err := json.Unmarshal([]byte(`{"myApp":{"id":"a"},"hostDesiredState":{"hostId":"h","sweepMode":"APPLY","workers":[`+row+`]}}`), &one); err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]hostpoller.RelaunchWorker{
		"host-wide":  rowFromDesired(wide.HostDesiredState.Workers[0]),
		"one worker": rowFromDesired(one.HostDesiredState.Workers[0]),
	} {
		if got.Lifecycle != "SHORT_LIVED" || got.Desired != "STOPPED" || got.Reason != "NO_OPEN_TASK" || got.SessionID != "" {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// #3972 (AT0.14493.1.2 F11): the rest of the mapping the end reads: an open session id comes through, a row with
// no `desired` has none, and the worktrees are copied, for both documents.
func TestBothDesiredStateDocumentsCarrySessionDesiredAndWorktreesIntoTheRow3972(t *testing.T) {
	for name, tc := range map[string]struct {
		row       string
		session   string
		desired   string
		lifecycle string
		reason    string
		trees     []string
	}{
		"an open session, desired RUNNING": {`{"workerId":"w1","family":"claude","lifecycle":"LONG_LIVED","desired":"RUNNING","reason":"LONG_LIVED","openSessionId":"sess-9","worktrees":["r/w1","r/w2"]}`, "sess-9", "RUNNING", "LONG_LIVED", "LONG_LIVED", []string{"r/w1", "r/w2"}},
		"no desired state, no session":     {`{"workerId":"w1","family":"claude","lifecycle":"SHORT_LIVED","desired":null,"reason":"LEAVE_ALONE","openSessionId":null,"worktrees":[]}`, "", "", "SHORT_LIVED", "LEAVE_ALONE", []string{}},
	} {
		doc := `{"myApp":{"id":"a"},"hostDesiredState":{"hostId":"h","sweepMode":"APPLY","workers":[` + tc.row + `]}}`
		var wide gen.HostRelaunchSnapshotResponse
		if err := json.Unmarshal([]byte(doc), &wide); err != nil {
			t.Fatal(err)
		}
		var one gen.HostRelaunchWorkerResponse
		if err := json.Unmarshal([]byte(doc), &one); err != nil {
			t.Fatal(err)
		}
		for which, got := range map[string]hostpoller.RelaunchWorker{
			"host-wide":  rowFromDesired(wide.HostDesiredState.Workers[0]),
			"one worker": rowFromDesired(one.HostDesiredState.Workers[0]),
		} {
			if got.WorkerID != "w1" || got.SessionID != tc.session || got.Desired != tc.desired || got.Lifecycle != tc.lifecycle || got.Reason != tc.reason || got.Worktrees == nil /* rowFromDesired always makes a slice, so a --json row carries [] not null */ || !slices.Equal(got.Worktrees, tc.trees) {
				t.Errorf("%s, %s: %+v", name, which, got)
			}
		}
	}
}
