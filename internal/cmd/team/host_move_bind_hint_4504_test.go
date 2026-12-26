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
	for _, want := range []string{"sess-1", "3m0s", "session resume-claim --session sess-1", "no longer live", "still live", "session start --force"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the hint must say %q: %s", want, msg)
		}
	}
	// The two routes are the halves of the message either side of "still live". Slice only when both markers are there, so a
	// reworded hint fails with its own message instead of an index panic.
	cut := strings.Index(msg, "still live")
	start := strings.Index(msg, "no longer live")
	if start < 0 || cut < start {
		t.Fatalf("the hint must name the idle route (\"no longer live\") before the live one (\"still live\"): %s", msg)
	}
	claim, live := msg[start:cut], msg[cut:]
	if strings.Contains(claim, "--force") {
		t.Errorf("the claim route needs no --force: %q", claim)
	}
	if strings.Contains(live, "resume-claim") {
		t.Errorf("the live route needs no claim: %q", live)
	}
}
