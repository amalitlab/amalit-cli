package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// The server takes a user's ID, handle or ama:user: URN on these commands and
// refuses an email (hadron-internal#117), so the CLI says so itself, before any
// request and before the confirmation, without repeating the address.
func TestUserFlagRefusesEmail117(t *testing.T) {
	const email = "Ada.Secret@acme.com"
	cases := map[string][]string{
		"member add":    {"app", "member", "add", "--role", "owner", "--app", memberApp, "--yes"},
		"member remove": {"app", "member", "remove", "--app", memberApp, "--yes"},
		// no --yes: the refusal comes before the confirmation, not as its "pass --yes" error
		"member remove (no --yes)":       {"app", "member", "remove", "--app", memberApp},
		"subscription revoke":            {"agent", "subscription", "revoke", "ama:agent:acme.com:helper", "--yes"},
		"subscription revoke (no --yes)": {"agent", "subscription", "revoke", "ama:agent:acme.com:helper"},
		"worker held":                    {"team", "worker", "held"},
	}
	for name, args := range cases {
		for _, ref := range []string{email, "  " + email + " ", "@ada"} {
			t.Run(name+"/"+ref, func(t *testing.T) {
				srv, calls := attnServer(t, map[string]string{})
				f, _ := testFactory(t)
				root := NewRootCmd(f)
				root.SetArgs(append(append([]string{}, args...), "--user", ref, "--server", srv.URL))
				err := root.Execute()
				if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
					t.Fatalf("want a usage error and no request, got err=%v ops=%v", err, opsOf2631(calls))
				}
				if strings.Contains(err.Error(), "--yes") {
					t.Errorf("the refusal comes before the confirmation: %v", err)
				}
				if !strings.Contains(err.Error(), "ama:user:") || strings.Contains(strings.ToLower(err.Error()), "acme.com") {
					t.Errorf("the refusal names the accepted forms and not the value: %v", err)
				}
			})
		}
	}
}
