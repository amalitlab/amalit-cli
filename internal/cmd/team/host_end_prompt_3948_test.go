package team

import (
	"encoding/json"
	"runtime"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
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
