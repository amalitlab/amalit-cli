package team

import (
	"strings"
	"testing"
)

// cli#4786: with no place to name (a probe that found no line) the refusal is as it was; only an unreadable screen carries one.
func TestResetRefusalWithoutAPlaceIsUnchanged4786(t *testing.T) {
	for _, reason := range []string{"unrecognized", "menu_or_question"} {
		if got, want := refuseResetContextAt(reason, "").Error(), refuseResetContext(reason).Error(); got != want {
			t.Errorf("%s: %q != %q", reason, got, want)
		}
	}
	if got, want := refuseResetContextAt("menu_or_question", "below_composer, row 1 from the bottom, 5 characters").Error(), refuseResetContext("menu_or_question").Error(); got != want {
		t.Errorf("only an unreadable screen carries a place: %q != %q", got, want)
	}
	if !strings.Contains(refuseResetContextAt("unrecognized", "above_composer, row 3 from the bottom, 9 characters").Error(), "above_composer, row 3 from the bottom, 9 characters") {
		t.Error("an unreadable screen names the place")
	}
}
