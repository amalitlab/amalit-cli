package team

import (
	"strings"
	"testing"
	"time"
)

// cli#4504 (BLIND F3 of #4484): the bind-timeout hint of `team host move` told the operator to add --force to the
// claim route. An idle session needs a claim and no force; a LIVE one needs force and no claim.
func TestHostMoveBindTimeoutHintSeparatesTheTwoRoutes4504(t *testing.T) {
	msg := hostMoveBindTimeoutMessage("sess-1", 3*time.Minute)
	for _, want := range []string{"sess-1", "3m0s", "session resume-claim --session sess-1", "still live", "session start --force"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the hint must say %q: %s", want, msg)
		}
	}
	claim := msg[strings.Index(msg, "no longer live"):strings.Index(msg, "still live")]
	if strings.Contains(claim, "--force") {
		t.Errorf("the claim route needs no --force: %q", claim)
	}
}
