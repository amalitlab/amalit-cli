package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// amalit-cli#4517 (amalit-server#8673, cor:agt:020:03): `input.expectedDrivenFrom` is the driver the caller was shown, the
// drivenFrom of a SESSION_DRIVEN_ELSEWHERE refusal, sent with the force retry so the takeover is refused if another
// host drove the session since. The CLI sends it automatically on its own --force retry, never as null (omitted when
// unset), never blank, and `--expected-driven-from` lets a caller that was shown a driver earlier name it.

const (
	drivenElsewhereB4517 = `{"errors":[{"message":"live elsewhere","extensions":{"code":"SESSION_DRIVEN_ELSEWHERE",` +
		`"drivenFrom":"host-b","lastSeenAt":"2026-12-26T08:30:00.000Z"}}],"data":null}`
	drivenElsewhereNoDriver4517 = `{"errors":[{"message":"live elsewhere","extensions":{"code":"SESSION_DRIVEN_ELSEWHERE",` +
		`"drivenFrom":null,"lastSeenAt":"2026-12-25T07:00:00.000Z"}}],"data":null}`
)

func resumed4517() string { return resumeStubs("RESUMED")["ResumeTeamSession"] }

// The retry carries the driver it was shown, once; the first request carries neither force nor the field.
func TestResumeForceRetrySendsTheDriverItWasShown4517(t *testing.T) {
	inputs, _, _, err := resumeRun4475(t, []string{drivenElsewhere4475, resumed4517()}, "--force")
	if err != nil {
		t.Fatalf("a forced resume must succeed after the refusal: %v", err)
	}
	if len(inputs) != 2 {
		t.Fatalf("want a first request and ONE retry, got %d", len(inputs))
	}
	if _, has := inputs[0]["expectedDrivenFrom"]; has {
		t.Errorf("the first request carries no expectedDrivenFrom: %v", inputs[0])
	}
	if inputs[1]["expectedDrivenFrom"] != "host-a" || inputs[1]["force"] != true {
		t.Errorf("the retry must carry force and expectedDrivenFrom host-a: %v", inputs[1])
	}
}

// Nothing was refused, so nothing was shown: the field is omitted, not null.
func TestResumeForceWithoutRefusalOmitsTheField4517(t *testing.T) {
	inputs, _, _, err := resumeRun4475(t, []string{resumed4517()}, "--force")
	if err != nil {
		t.Fatal(err)
	}
	if _, has := inputs[0]["expectedDrivenFrom"]; has {
		t.Errorf("expectedDrivenFrom must be omitted when nothing was shown (never null): %v", inputs[0])
	}
}

// A refusal that names no driver (a session that records none) gives nothing to send: the retry omits the field, never
// null and never blank (a blank is BAD_USER_INPUT).
func TestResumeForceRetryOmitsAnUnnamedDriver4517(t *testing.T) {
	for name, refusal := range map[string]string{
		"null":  drivenElsewhereNoDriver4517,
		"blank": strings.Replace(drivenElsewhereNoDriver4517, `"drivenFrom":null`, `"drivenFrom":"  "`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			inputs, _, _, err := resumeRun4475(t, []string{refusal, resumed4517()}, "--force")
			if err != nil {
				t.Fatal(err)
			}
			if len(inputs) != 2 || inputs[1]["force"] != true {
				t.Fatalf("want the force retry: %v", inputs)
			}
			if v, has := inputs[1]["expectedDrivenFrom"]; has {
				t.Errorf("an unnamed driver is not sent, got %#v", v)
			}
		})
	}
}

// The driver changed between the refusal and the retry: the server refuses again with the CURRENT driver. That is the
// answer (exit 5, server code kept): it names the new host and time, says the takeover was not made, and does not loop.
func TestResumeForceRetryRefusedAsChangedShowsTheNewDriver4517(t *testing.T) {
	inputs, other, _, err := resumeRun4475(t, []string{drivenElsewhere4475, drivenElsewhereB4517}, "--force")
	if err == nil {
		t.Fatal("a driver that changed since it was shown must refuse the takeover")
	}
	if len(inputs) != 2 {
		t.Fatalf("one retry at most, got %d requests", len(inputs))
	}
	if code := exitCodeFor(err); code != exitcode.Conflict {
		t.Errorf("exit = %d, want %d", code, exitcode.Conflict)
	}
	for _, want := range []string{"host-b", "2026-12-26T08:30:00.000Z", "host-a", "no claim was spent"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal must say %q: %v", want, err)
		}
	}
	if other["StartTeamSession"] != 0 {
		t.Errorf("nothing is started: %v", other)
	}
}

// --expected-driven-from names the driver the caller was shown: it is sent on the request, with or without --force.
func TestResumeExpectedDrivenFromFlagIsSent4517(t *testing.T) {
	inputs, _, _, err := resumeRun4475(t, []string{resumed4517()}, "--expected-driven-from", "host-a")
	if err != nil {
		t.Fatal(err)
	}
	if inputs[0]["expectedDrivenFrom"] != "host-a" {
		t.Errorf("the flag must be sent: %v", inputs[0])
	}
	if _, has := inputs[0]["force"]; has {
		t.Errorf("the flag is not force: %v", inputs[0])
	}
}

// The flag with --force and a refusal that names the SAME driver: the retry carries it (not a second, different value).
func TestResumeExpectedDrivenFromWithForceRetriesWithIt4517(t *testing.T) {
	inputs, _, _, err := resumeRun4475(t, []string{drivenElsewhere4475, resumed4517()}, "--force", "--expected-driven-from", "host-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 2 || inputs[1]["expectedDrivenFrom"] != "host-a" || inputs[1]["force"] != true {
		t.Errorf("the retry must carry force and host-a: %v", inputs)
	}
}

// The caller expected host-a but the refusal shows host-b: that driver was never shown to them, so --force does not take
// it over. One request, the refusal as the answer, no retry.
func TestResumeExpectedDrivenFromThatDiffersIsNotForced4517(t *testing.T) {
	inputs, _, _, err := resumeRun4475(t, []string{drivenElsewhereB4517, resumed4517()}, "--force", "--expected-driven-from", "host-a")
	if err == nil {
		t.Fatal("a driver other than the expected one must not be taken over")
	}
	if len(inputs) != 1 {
		t.Fatalf("no retry, got %d requests", len(inputs))
	}
	if code := exitCodeFor(err); code != exitcode.Conflict {
		t.Errorf("exit = %d, want %d", code, exitcode.Conflict)
	}
	for _, want := range []string{"host-b", "host-a"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal must name %q: %v", want, err)
		}
	}
}

// A blank value is refused before anything is sent, loudly, not dropped.
func TestResumeExpectedDrivenFromBlankIsRefusedLocally4517(t *testing.T) {
	for _, v := range []string{"", "   "} {
		inputs, _, _, err := resumeRun4475(t, []string{resumed4517()}, "--expected-driven-from", v)
		if code := exitCodeFor(err); code != exitcode.Usage {
			t.Errorf("%q: exit = %d, want %d: %v", v, code, exitcode.Usage, err)
		}
		if len(inputs) != 0 {
			t.Errorf("%q: nothing may be sent, got %d requests", v, len(inputs))
		}
	}
}

// It judges an open session's driver, which only a resume has: with a worker named it is refused rather than dropped.
func TestResumeExpectedDrivenFromDoesNotApplyToANamedStart4517(t *testing.T) {
	inputs, other, _, err := resumeRun4475(t, []string{resumed4517()}, "--as", "Jorge", "--expected-driven-from", "host-a")
	if code := exitCodeFor(err); code != exitcode.Usage {
		t.Fatalf("exit = %d, want %d: %v", code, exitcode.Usage, err)
	}
	if err == nil || !strings.Contains(err.Error(), "--expected-driven-from") {
		t.Errorf("the refusal must name the flag: %v", err)
	}
	if len(inputs) != 0 || other["StartTeamSession"] != 0 {
		t.Errorf("nothing may be sent: %d resume requests, %v", len(inputs), other)
	}
}

// A server that has force but not the field refuses the retry's input: that is the answer (exit 2, the field named), not a
// silent retry without the check, and not a third request.
func TestResumeForceRetryOnAServerWithoutTheFieldIsRefusedLoudly4517(t *testing.T) {
	old := `{"errors":[{"message":"Variable \"$input\" got invalid value; Field \"expectedDrivenFrom\" is not defined by type \"ResumeSessionInput\".","extensions":{"code":"BAD_USER_INPUT"}}]}`
	inputs, _, _, err := resumeRun4475(t, []string{drivenElsewhere4475, old, resumed4517()}, "--force")
	if code := exitCodeFor(err); code != exitcode.Usage {
		t.Fatalf("exit = %d, want %d: %v", code, exitcode.Usage, err)
	}
	if err == nil || !strings.Contains(err.Error(), "expectedDrivenFrom") || !strings.Contains(err.Error(), "No claim was spent") {
		t.Errorf("the refusal must name the field and say nothing was spent: %v", err)
	}
	if len(inputs) != 2 {
		t.Errorf("the retry is not repeated without the field: got %d requests", len(inputs))
	}
}
