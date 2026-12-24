package team

import (
	"strings"
	"testing"
)

// hadron-cli#4418: each refusal says what to do, and only a person-typing refusal offers the override.
func TestRefusalHintsFitTheReason4418(t *testing.T) {
	for reason, c := range map[string]struct{ want, not string }{
		refusalDraft:       {"--no-terminal-check", "session shed"},
		refusalMenu:        {"--no-terminal-check", "session shed"},
		refusalNoTerminal:  {"session shed", "--no-terminal-check"},
		refusalUnsupported: {"cannot be typed into on this platform", "--no-terminal-check"},
		refusalNoBinding:   {"session shed", "--no-terminal-check"},
		refusalOrca:        {"Orca", "--no-terminal-check"},
	} {
		msg := refuseResetContext(reason).Error()
		if !strings.Contains(msg, c.want) || strings.Contains(msg, c.not) || !strings.Contains(msg, "Nothing was written") {
			t.Errorf("%s: %s", reason, msg)
		}
	}
}
