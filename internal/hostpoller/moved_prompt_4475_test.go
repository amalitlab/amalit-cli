package hostpoller

import (
	"strings"
	"testing"
)

// hadron-cli#4475 over amalit-server#8433: a moved worker's session is normally still live and was last driven from the
// source host, so a plain `session start` on the target is refused SESSION_DRIVEN_ELSEWHERE and the move times out
// waiting for the binding. The operator's move has already checked that the source agent stopped, so the moved agent
// resumes with --force (still no --as: nothing is started or ended).
func TestMovedPromptResumesWithForce4475(t *testing.T) {
	p := movedPrompt("Iris")
	if !strings.Contains(p, "amalit team session start --force") {
		t.Errorf("the moved agent must resume with --force: %q", p)
	}
	if !strings.Contains(p, "do not pass --as") {
		t.Errorf("--as still starts a new session and must stay forbidden: %q", p)
	}
	if strings.Contains(p, "start --as") {
		t.Errorf("the prompt must not tell the agent to start with --as: %q", p)
	}
}
