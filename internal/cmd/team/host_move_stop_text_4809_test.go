package team

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
)

// cli#4809: a move's stop error goes to the operator's own terminal, which keeps the rendered command line; it is never reported.
func TestMoveStopErrorKeepsTheHostOnlyText4809(t *testing.T) {
	err := moveStopError([]hostpoller.AgentStop{
		{PID: 1, Stopped: true, Detail: "terminated pid 1 (claude)"},
		{PID: 2, Detail: "pid 2 (claude) was not touched", Local: "pid 2 (/home/alice/bin/claude --flag) was not touched"},
	})
	if err == nil || !strings.Contains(err.Error(), "/home/alice/bin/claude --flag") {
		t.Fatalf("the operator's error must carry the host-only text: %v", err)
	}
	if moveStopError([]hostpoller.AgentStop{{PID: 1, Stopped: true, Detail: "x"}}) != nil {
		t.Fatal("a stopped process is no error")
	}
}
