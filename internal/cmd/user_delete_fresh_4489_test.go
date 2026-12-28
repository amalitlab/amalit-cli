package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// amalit-cli#4489 over amalit-server#8539 (server 0.132.0): deleteUser answers FRESH_SIGN_IN_REQUIRED to every caller
// except a person on a portal sign-in at most ten minutes old. The command stays as a pointer: one plain line naming the
// portal's account page, a stable exit code, no raw error. Twin: amalit-portal#3645.

func freshRefusal4489() map[string]string {
	return map[string]string{"DeleteUser": `{"errors":[{"message":"a fresh sign-in is required","path":["deleteUser"],"extensions":{"code":"FRESH_SIGN_IN_REQUIRED"}}],"data":null}`}
}

func TestUserDeletePointsAtThePortalOnFreshSignIn4489(t *testing.T) {
	cases := map[string]struct {
		args    []string
		want    []string
		notWant []string
	}{
		"own account": {
			args:    []string{"user", "delete", "--yes"},
			want:    []string{"delete your account from the account page in the portal", "fresh sign-in", "Nothing was deleted"},
			notWant: []string{"admin", "--user"},
		},
		"another user (platform admin)": {
			args: []string{"user", "delete", "--user", "@old", "--reason", "GDPR", "--yes"},
			// Also right when --user names yourself: it says to omit --user for your own account.
			want:    []string{"fresh sign-in", "admin", "/app/user/<id>", "omit --user", "/app/account", "Nothing was deleted"},
			notWant: []string{"delete your account from the account page", "no portal page", "yet"},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := exec1344(t, freshRefusal4489(), "DeleteUser", c.args...)
			if r.err == nil {
				t.Fatal("the refusal must be an error")
			}
			if got := exitCodeFor(r.err); got != exitcode.Forbidden {
				t.Errorf("exit code %d, want %d (Forbidden): a stable code, not the generic _REQUIRED usage error", got, exitcode.Forbidden)
			}
			msg := r.err.Error()
			for _, w := range c.want {
				if !strings.Contains(msg, w) {
					t.Errorf("message lacks %q: %s", w, msg)
				}
			}
			for _, w := range c.notWant {
				if strings.Contains(msg, w) {
					t.Errorf("message must not contain %q: %s", w, msg)
				}
			}
			if strings.Contains(msg, "FRESH_SIGN_IN_REQUIRED") || strings.Contains(msg, "a fresh sign-in is required") || strings.Contains(msg, "\n") {
				t.Errorf("one plain line, no raw server text or code: %q", msg)
			}
			if env := renderJSON3315(t, r.err); env["serverCode"] != "FRESH_SIGN_IN_REQUIRED" || env["code"] != float64(exitcode.Forbidden) {
				t.Errorf("--json keeps the server code in the error body and the exit code: %v", env)
			}
		})
	}
}

// A refusal that is not the whole answer is not taken for it: the pointer only replaces a pure FRESH_SIGN_IN_REQUIRED.
func TestUserDeleteOtherRefusalsAreUnchanged4489(t *testing.T) {
	r := exec1344(t, map[string]string{"DeleteUser": `{"errors":[{"message":"sole owner","path":["deleteUser"],"extensions":{"code":"SOLE_ORG_OWNER"}}],"data":null}`}, "DeleteUser", "user", "delete", "--yes")
	if r.err == nil || strings.Contains(r.err.Error(), "account page in the portal") {
		t.Fatalf("another refusal must not become the portal pointer: %v", r.err)
	}
	if env := renderJSON3315(t, r.err); env["serverCode"] != "SOLE_ORG_OWNER" {
		t.Errorf("SOLE_ORG_OWNER keeps its own code: %v", env)
	}
}

// A whole answer is the pointer only when every error is FRESH_SIGN_IN_REQUIRED: beside another error it proves nothing
// about what the server did, so it is not turned into "nothing was deleted".
func TestUserDeleteMixedRefusalIsNotThePointer4489(t *testing.T) {
	mixed := `{"errors":[{"message":"a fresh sign-in is required","path":["deleteUser"],"extensions":{"code":"FRESH_SIGN_IN_REQUIRED"}},{"message":"sole owner","path":["deleteUser"],"extensions":{"code":"SOLE_ORG_OWNER"}}],"data":null}`
	r := exec1344(t, map[string]string{"DeleteUser": mixed}, "DeleteUser", "user", "delete", "--yes")
	if r.err == nil || strings.Contains(r.err.Error(), "Nothing was deleted") || strings.Contains(r.err.Error(), "account page in the portal") {
		t.Errorf("a mixed answer must not claim the pointer's 'nothing was deleted': %v", r.err)
	}
	if env := renderJSON3315(t, r.err); env["serverCode"] == "FRESH_SIGN_IN_REQUIRED" {
		t.Errorf("a code that rides beside another error is not kept as the answer: %v", env)
	}
}

// cli#4492: amalit-portal#3646 shipped the admin page (amalit-portal#3721, route /app/user/<id>, served on production), so
// the pointer, the command's help and agentic-usage.md all name it together: deleting ANOTHER account is done on the admin
// user page; deleting your OWN stays on the account page (/app/account). None may still say the page does not exist.
func TestUserDeleteNamesTheAdminPageEverywhere4492(t *testing.T) {
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	del, _, err := root.Find([]string{"user", "delete"})
	if err != nil || del == nil || del.Name() != "delete" {
		t.Fatalf("user delete not found: %v", err)
	}
	for name, text := range map[string]string{"help (Long)": del.Long, "agentic-usage.md": agentic.Doc()} {
		if !strings.Contains(text, "/app/user/<id>") {
			t.Errorf("%s does not name the admin user page /app/user/<id>", name)
		}
		for _, gone := range []string{"no page for admin deletion", "has no page for it yet", "no portal page for admin deletion"} {
			if strings.Contains(text, gone) {
				t.Errorf("%s still says %q", name, gone)
			}
		}
	}
}
