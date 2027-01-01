package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4704 item 4: the --json failure envelope a script actually reads carries serverCode ACCOUNT_SUSPENDED (and
// the exit code 8), so it can tell a suspension from any other exit 8; a plain FORBIDDEN carries none, as before.
func TestRenderedJSONEnvelopeCarriesTheSuspensionCode4704(t *testing.T) {
	for code, want := range map[string]string{"ACCOUNT_SUSPENDED": "ACCOUNT_SUSPENDED", "FORBIDDEN": ""} {
		s := suspendedServer4692(t, code)
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"memory", "ls", "--json", "--server", s.url})
		err := root.Execute()
		if err == nil {
			t.Fatalf("%s: want a refusal", code)
		}
		if got := renderError(f, err); got != exitcode.Forbidden {
			t.Errorf("%s: exit %d, want %d", code, got, exitcode.Forbidden)
		}
		var envelope struct {
			Error struct {
				Code       int    `json:"code"`
				ServerCode string `json:"serverCode"`
				Message    string `json:"message"`
			} `json:"error"`
		}
		rendered := out.String() + stderrOf2552(t, f)
		if err := json.Unmarshal([]byte(rendered), &envelope); err != nil {
			t.Fatalf("%s: %v in %q", code, err, rendered)
		}
		if envelope.Error.ServerCode != want || envelope.Error.Code != exitcode.Forbidden {
			t.Errorf("%s: envelope %+v, want serverCode %q and code 8 (%s)", code, envelope.Error, want, rendered)
		}
		if code == "ACCOUNT_SUSPENDED" && !strings.Contains(strings.ToLower(envelope.Error.Message), "suspended") {
			t.Errorf("message %q does not say suspended", envelope.Error.Message)
		}
	}
}

// cli#4704 item 7: the message states only what the CLI can check. That nothing was deleted, and who can lift the
// suspension, are server facts it cannot see, so it does not say them.
func TestSuspendedMessageStatesNoServerFactItCannotCheck4704(t *testing.T) {
	s := suspendedServer4692(t, "ACCOUNT_SUSPENDED")
	_, _, err := runCmd(t, s.url, "memory", "ls", "--json")
	if err == nil {
		t.Fatal("want a refusal")
	}
	msg := strings.ToLower(err.Error())
	for _, claim := range []string{"deleted", "administrator", "works again", "everything works"} {
		if strings.Contains(msg, claim) {
			t.Errorf("the message claims %q, which the CLI cannot check: %q", claim, err)
		}
	}
	if !strings.Contains(msg, "suspended") || !strings.Contains(msg, "lifted") {
		t.Errorf("message %q must say the account is suspended and until what", err)
	}
}
