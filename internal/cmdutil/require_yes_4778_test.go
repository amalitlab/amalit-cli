package cmdutil

import (
	"errors"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// The non-interactive refusal is one rule (RequireYes) that Confirm, ConfirmDeletion and `channel member rm` share (cli#4778).
// This pins the text and exit code each of the three gives, which were the same before the helper existed: a change to any one
// (its text, its code, or the condition) fails here.
func TestTheNonInteractiveRefusalIsOneRuleWithTheTextsItAlwaysHad4778(t *testing.T) {
	const proceed = "refusing to proceed without --yes in non-interactive mode"
	const del = "refusing to delete without --yes in non-interactive mode (the target given is not shown)"
	off, _, _ := output.Test()
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"Confirm":         {Confirm(off, false, "Proceed?"), proceed},
		"ConfirmDeletion": {ConfirmDeletion(off, false, "memory x"), del},
		"RequireYes":      {RequireYes(off, false, ProceedRefusal), proceed},
	} {
		var ee *exitcode.CodedError
		if !errors.As(c.err, &ee) || ee.Code != exitcode.Usage || ee.Error() != c.want {
			t.Errorf("%s: want Usage (2) %q, got %v", name, c.want, c.err)
		}
	}
	// --yes, or a terminal to ask on, is not a refusal, for the helper alone.
	if err := RequireYes(off, true, ProceedRefusal); err != nil {
		t.Errorf("--yes must pass: %v", err)
	}
	on, _, _ := output.TestTTY("")
	if err := RequireYes(on, false, ProceedRefusal); err != nil {
		t.Errorf("a terminal must pass (the prompt asks): %v", err)
	}
}
