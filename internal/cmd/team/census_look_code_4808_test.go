package team

import "testing"

// cli#4808 condition 2: the CLI's own display of a binding refusal shows the new code, and treats a code it does not know as
// withheld (a generic refusal), never as one of the known ones.
func TestTheRecordCauseShowsLookFailedAndWithholdsAnUnknownCode4808(t *testing.T) {
	for cause, want := range map[string]string{
		"iris record look_failed":     "iris record look_failed",
		"iris record link":            "iris record link",
		"iris record some_future_one": "withheld",
		"iris record look_failed2":    "withheld",
	} {
		if got := shaped(safeCause, cause); got != want {
			t.Errorf("shaped(%q) = %q, want %q", cause, got, want)
		}
	}
}
