package team

import (
	"runtime"
	"testing"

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
	// Relaunch needs a source; its refusal comes after the end prompt is wired, which is what is pinned.
	_ = wirePlatformOrca(p, cfg, &hostServer{}, hostpoller.AssignmentProfiles{Get: p.Current})
	if !p.EndPromptEnabled() {
		t.Fatal("wirePlatformOrca must enable the built-in end prompt")
	}
}
