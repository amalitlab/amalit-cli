package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4504: the polish and test gaps of #4484 (the informed takeover of a live session another host drove).

// The refusal without --force is printed text of a self-reported host: control characters never reach the terminal,
// in the host and in the time alike.
func TestDrivenElsewhereRefusalShowsTheDriverSafely4504(t *testing.T) {
	forged := strings.Replace(drivenElsewhere4475, `host-a`, `host-a\u001b[2J\nforged: line`, 1)
	forged = strings.Replace(forged, `2026-12-25T07:00:00.000Z`, `07:00\u001b[31m`, 1)
	// The replacements must have taken effect, or the safety checks below prove nothing.
	if !strings.Contains(forged, `host-a\u001b[2J\nforged: line`) || !strings.Contains(forged, `07:00\u001b[31m`) {
		t.Fatalf("the forged fixture did not take: %s", forged)
	}
	_, _, _, err := resumeRun4475(t, []string{forged})
	if err == nil {
		t.Fatal("want the refusal")
	}
	if strings.ContainsAny(err.Error(), "\x1b") || strings.Contains(err.Error(), "\nforged: line") {
		t.Errorf("the refusal must pass drivenFrom and lastSeenAt through SafeLine: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "host-a") {
		t.Errorf("the driver is still shown: %q", err.Error())
	}
}

// The refusal tells the caller how to proceed: the same command, with --force.
func TestDrivenElsewhereRefusalSaysToRerunTheSameCommand4504(t *testing.T) {
	_, _, _, err := resumeRun4475(t, []string{drivenElsewhere4475})
	if err == nil || !strings.Contains(err.Error(), "re-run the same command with --force") {
		t.Errorf("the refusal must say to re-run the same command with --force: %v", err)
	}
}

// A forced retry that is refused for another reason is that reason's answer: the other refusal shows, one retry only.
func TestForcedRetryAnsweredWithAnotherRefusalIsThatAnswer4504(t *testing.T) {
	other := `{"errors":[{"message":"not allowed","extensions":{"code":"RESUME_REFUSED","reason":"LIFECYCLE"}}],"data":null}`
	for name, tc := range map[string]struct{ answer, text string }{
		"worker mismatch": {strings.Replace(mismatchRefusal, "%s", "CLAIM", 1), "was last bound to worker Iris"},
		"another reason":  {other, "not allowed"},
	} {
		answer := tc.answer
		t.Run(name, func(t *testing.T) {
			inputs, _, _, err := resumeRun4475(t, []string{drivenElsewhere4475, answer}, "--force")
			if err == nil {
				t.Fatal("a refused retry is an error")
			}
			if len(inputs) != 2 {
				t.Errorf("one retry at most, got %d requests", len(inputs))
			}
			if strings.Contains(err.Error(), "was last driven from host") {
				t.Errorf("the second answer is not a driven-elsewhere refusal: %v", err)
			}
			if !strings.Contains(err.Error(), tc.text) {
				t.Errorf("the second answer's own message must surface (%q): %v", tc.text, err)
			}
			if code := exitCodeFor(err); code != exitcode.Conflict {
				t.Errorf("exit = %d, want %d (the second answer's)", code, exitcode.Conflict)
			}
		})
	}
}

// tookOver stays null when nothing was displaced: a plain resume, and a force that was never needed.
func TestTookOverIsNullWhenNothingWasDisplaced4504(t *testing.T) {
	for name, args := range map[string][]string{"plain": nil, "force not needed": {"--force"}} {
		t.Run(name, func(t *testing.T) {
			got, requests := readTookOverCounting4508(t, []string{resumeStubs("RESUMED")["ResumeTeamSession"]}, args...)
			if got != nil {
				t.Errorf("tookOver = %v, want null", got)
			}
			if requests != 1 {
				t.Errorf("a resume nothing refused is one request, got %d", requests)
			}
		})
	}
}
