package team

import (
	"path/filepath"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/hostkey"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// amalit-cli#4628 slice 3: worker.relaunch matches a worktree's binding against the App the server says the operation
// belongs to, so the collect adapter keeps it.
func TestOperationFromKeepsTheApp4628(t *testing.T) {
	op := operationFrom(&gen.HostOperationFields{Id: "op1", AppId: "app-4628", Type: "worker.relaunch", WorkerId: "w1", Args: []byte(`{"workerId":"w1","sessionId":"s1"}`)})
	if op.AppID != "app-4628" || op.Args["sessionId"] != "s1" {
		t.Fatalf("operation = %+v", op)
	}
}

// The config poller knows the server it checks in with, so worker.relaunch can match a binding to it.
func TestConfigPollerKnowsItsServer4628(t *testing.T) {
	dir := t.TempDir()
	cfg := &hostpoller.Config{StateFile: filepath.Join(dir, "state.json")}
	st, err := hostpoller.LoadState(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	p := newConfigPoller(cfg, &hostServer{}, st, hostkey.Key{Server: "https://srv.example/", Value: "hk"}, nil)
	if got := p.ServerURL(); got != "https://srv.example" {
		t.Fatalf("server = %q", got)
	}
}
