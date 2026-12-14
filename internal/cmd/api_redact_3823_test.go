package cmd

import (
	"strings"
	"testing"
)

// cli#3823 (SEC F1 at a3a5083f, Peter's ruling 7698525793): `hadron api` ran
// RequireSecureURL, whose parse error printed the start of a mistyped password
// ("invalid port", "invalid URL escape"). Fixed text only, prefix kept.
func TestAPIUnparseableServerPrintsNoPasswordFragment3823(t *testing.T) {
	for _, server := range []string{
		"https://user:S3CRET#tail@host.example",
		"https://user:S3CRET?tail@host.example",
		"https://user:S3CRET/tail@host.example",
		"https://user:S3C%zzRET@host.example",
		"https://user:12S3CRET/x@host.example:bad",
	} {
		f, out := testFactory(t)
		errOut := &strings.Builder{}
		f.IOStreams.ErrOut = errOut
		root := NewRootCmd(f)
		root.SetArgs([]string{"api", "{ __typename }", "--server", server})
		err := root.Execute()
		all := out.String() + errOut.String()
		if err != nil {
			all += err.Error()
		}
		if strings.Contains(all, "S3CRET") || strings.Contains(all, "RET") || strings.Contains(all, "tail") {
			t.Errorf("--server %q leaks a password fragment:\n%s", server, all)
		}
		if err == nil || !strings.Contains(all, "invalid server URL") {
			t.Errorf("--server %q: want an `invalid server URL` refusal, got %v", server, err)
		}
	}
}
