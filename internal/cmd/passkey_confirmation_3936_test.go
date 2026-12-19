package cmd

import (
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3936 (hadron-server#6560, #7225): where the server's passkey switches are on, creating an API key, deleting an
// account and granting the OWNER role no longer happen in the call. The server stages a request and answers a coded
// refusal; the person completes it on a server page. The commands hand over the link and say the act is pending; they
// never report success, print no key, and never complete the confirmation themselves.

const (
	confirmURL3936 = "https://alpha.example/confirmations/req-3936?a=1&b=%2F"
	confirmID3936  = "req-3936"
)

// the five doors, each as the command a person types. `op` is the GraphQL operation the command sends.
var confirmDoors3936 = []struct {
	name, op, field string
	args            []string
}{
	{"auth token create", "CreateUserApiKey", "createUserApiKey", []string{"auth", "token", "create", "--label", "laptop"}},
	{"user delete", "DeleteUser", "deleteUser", []string{"user", "delete", "--yes"}},
	{"org member add OWNER", "AddOrgMember", "addOrgMember", []string{"org", "member", "add", "acme.com", "--user", "alice@acme.com", "--role", "OWNER"}},
	{"org member set-role OWNER", "UpdateOrgMember", "updateOrgMember", []string{"org", "member", "set-role", "acme.com", "--user", "alice@acme.com", "--role", "OWNER"}},
	{"org invite create OWNER", "CreateUserInvitation", "createUserInvitation", []string{"org", "invite", "create", "alice@acme.com", "--org", "acme.com", "--role", "OWNER"}},
}

func refusal3936(field, code, extra string) string {
	return `{"errors":[{"message":"server words","path":["` + field + `"],"extensions":{"code":"` + code + `"` + extra + `}}]}`
}

func staged3936(field string) string {
	return refusal3936(field, "PASSKEY_CONFIRMATION_REQUIRED", `,"requestId":"`+confirmID3936+`","ceremonyUrl":`+mustJSON2631(confirmURL3936))
}

func runDoor3936(t *testing.T, answer string, op string, args []string, asJSON bool) (string, *[]attnCall, error) {
	t.Helper()
	srv, calls := attnServer(t, map[string]string{op: answer})
	f, out := testFactory(t)
	if asJSON {
		f.JSON = true
	}
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{}, args...), "--server", srv.URL))
	err := root.Execute()
	return out.String(), calls, err
}

// On the confirmation refusal each command prints the link, says the act is pending, reports no success and no key,
// exits 5 (a state the caller cannot retry away), and makes exactly the one call: it never completes the page.
func TestPasskeyConfirmationPendingPrintsTheLink3936(t *testing.T) {
	for _, d := range confirmDoors3936 {
		t.Run(d.name, func(t *testing.T) {
			out, calls, err := runDoor3936(t, staged3936(d.field), d.op, d.args, false)
			if err == nil || exitCodeFor(err) != exitcode.Conflict {
				t.Fatalf("exit=%d want %d: %v", exitCodeFor(err), exitcode.Conflict, err)
			}
			for _, want := range []string{"pending", "request id: " + confirmID3936, "link: " + confirmURL3936 + "\n", "passkey"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("missing %q in %q", want, err.Error())
				}
			}
			for _, typed := range []string{"alice@acme.com", "acme.com", "laptop"} {
				if strings.Contains(err.Error(), typed) {
					t.Errorf("a typed value is not echoed in a refusal (cli#3114): %q in %q", typed, err.Error())
				}
			}
			for _, bad := range []string{"✓", "hdr_user_", "Created", "Deleted", "invited"} {
				if strings.Contains(out+err.Error(), bad) {
					t.Errorf("a pending act must not read as done: found %q in %q / %q", bad, out, err.Error())
				}
			}
			if out != "" {
				t.Errorf("no success output on stdout: %q", out)
			}
			if got := opsOf2631(calls); len(got) != 1 || got[0] != d.op {
				t.Errorf("one call and no completion: %v", got)
			}
		})
	}
}

// --json carries the code, the request id and the link exactly as the server sent them.
func TestPasskeyConfirmationPendingJSON3936(t *testing.T) {
	for _, d := range confirmDoors3936 {
		t.Run(d.name, func(t *testing.T) {
			out, _, err := runDoor3936(t, staged3936(d.field), d.op, d.args, true)
			if err == nil || out != "" {
				t.Fatalf("a refusal with nothing on stdout: out=%q err=%v", out, err)
			}
			env := renderJSON3315(t, err)
			if env["serverCode"] != "PASSKEY_CONFIRMATION_REQUIRED" || env["requestId"] != confirmID3936 || env["ceremonyUrl"] != confirmURL3936 || env["code"] != float64(exitcode.Conflict) {
				t.Errorf("envelope: %v", env)
			}
		})
	}
}

// A link that could act on a terminal is not printed as text; --json still carries it exactly.
func TestPasskeyConfirmationUnsafeLinkIsWithheld3936(t *testing.T) {
	const evil = "https://alpha.example/confirmations/x\u202eevil"
	answer := refusal3936("createUserApiKey", "PASSKEY_CONFIRMATION_REQUIRED", `,"requestId":"`+confirmID3936+`","ceremonyUrl":`+mustJSON2631(evil))
	_, _, err := runDoor3936(t, answer, "CreateUserApiKey", []string{"auth", "token", "create"}, false)
	if err == nil || strings.Contains(err.Error(), "\u202e") || !strings.Contains(err.Error(), "--json") {
		t.Fatalf("withheld from text, pointing at --json: %v", err)
	}
	if env := renderJSON3315(t, err); env["ceremonyUrl"] != evil {
		t.Errorf("--json carries the link exactly: %v", env["ceremonyUrl"])
	}
}

// A person with no passkey is told to register one first; nothing was staged.
func TestPasskeyRegistrationRequired3936(t *testing.T) {
	for _, d := range confirmDoors3936 {
		t.Run(d.name, func(t *testing.T) {
			out, _, err := runDoor3936(t, refusal3936(d.field, "PASSKEY_REGISTRATION_REQUIRED", ""), d.op, d.args, false)
			if err == nil || out != "" || exitCodeFor(err) != exitcode.Forbidden {
				t.Fatalf("exit=%d want %d out=%q err=%v", exitCodeFor(err), exitcode.Forbidden, out, err)
			}
			for _, want := range []string{"Register a passkey", "Nothing was done"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("missing %q in %q", want, err.Error())
				}
			}
			env := renderJSON3315(t, err)
			if env["serverCode"] != "PASSKEY_REGISTRATION_REQUIRED" {
				t.Errorf("--json carries the code: %v", env)
			}
			if _, has := env["requestId"]; has {
				t.Errorf("no request id when nothing was staged: %v", env)
			}
		})
	}
}

// hadron-server#7225 (head 8e9bfc05): a person whose every live passkey is still in its first-passkey window is refused
// at the door with PASSKEY_COOLING_OFF and windowEndsAt, and nothing is staged. The command says when to try again.
func TestPasskeyCoolingOff3936(t *testing.T) {
	const ends = "2026-12-20T12:00:00.000Z"
	for _, d := range confirmDoors3936 {
		t.Run(d.name, func(t *testing.T) {
			out, _, err := runDoor3936(t, refusal3936(d.field, "PASSKEY_COOLING_OFF", `,"windowEndsAt":"`+ends+`"`), d.op, d.args, false)
			if err == nil || out != "" || exitCodeFor(err) != exitcode.Forbidden {
				t.Fatalf("exit=%d want %d out=%q err=%v", exitCodeFor(err), exitcode.Forbidden, out, err)
			}
			for _, want := range []string{"waiting period", ends, "Nothing was done"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("missing %q in %q", want, err.Error())
				}
			}
			if env := renderJSON3315(t, err); env["serverCode"] != "PASSKEY_COOLING_OFF" {
				t.Errorf("--json carries the code: %v", env)
			}
		})
	}
}

// A worker session, an App key, a run or an impersonation gets the confirmation code with no id and no link: nothing
// was staged, and the command does not pretend a request is open.
func TestPasskeyConfirmationWithoutAnIDStagedNothing3936(t *testing.T) {
	for _, d := range confirmDoors3936 {
		t.Run(d.name, func(t *testing.T) {
			_, _, err := runDoor3936(t, refusal3936(d.field, "PASSKEY_CONFIRMATION_REQUIRED", ""), d.op, d.args, false)
			if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("exit=%d want %d: %v", exitCodeFor(err), exitcode.Usage, err)
			}
			for _, want := range []string{"Nothing was done", "person signed in as themselves"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("missing %q in %q", want, err.Error())
				}
			}
			if strings.Contains(err.Error(), "request id") {
				t.Errorf("no request is open: %q", err.Error())
			}
			if env := renderJSON3315(t, err); env["serverCode"] != "PASSKEY_CONFIRMATION_REQUIRED" {
				t.Errorf("--json carries the code: %v", env)
			}
		})
	}
}

// A sixth open request is refused: nothing staged, the person waits for the others to expire or completes them.
func TestActConfirmationLimit3936(t *testing.T) {
	for _, d := range confirmDoors3936 {
		t.Run(d.name, func(t *testing.T) {
			_, _, err := runDoor3936(t, refusal3936(d.field, "ACT_CONFIRMATION_LIMIT", ""), d.op, d.args, false)
			if err == nil || exitCodeFor(err) != exitcode.Conflict {
				t.Fatalf("exit=%d want %d: %v", exitCodeFor(err), exitcode.Conflict, err)
			}
			if !strings.Contains(err.Error(), "already open") || !strings.Contains(err.Error(), "Nothing was done") {
				t.Errorf("says why and that nothing was staged: %q", err.Error())
			}
			if env := renderJSON3315(t, err); env["serverCode"] != "ACT_CONFIRMATION_LIMIT" {
				t.Errorf("--json carries the code: %v", env)
			}
		})
	}
}

// The code riding beside another error, or below the mutation, proves nothing about what was staged: it is not claimed.
func TestPasskeyConfirmationIsOnlyClaimedWhenItIsTheWholeAnswer3936(t *testing.T) {
	mixed := `{"errors":[{"message":"a","path":["createUserApiKey"],"extensions":{"code":"PASSKEY_CONFIRMATION_REQUIRED","requestId":"` + confirmID3936 + `","ceremonyUrl":"` + confirmURL3936 + `"}},{"message":"b","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`
	_, _, err := runDoor3936(t, mixed, "CreateUserApiKey", []string{"auth", "token", "create"}, false)
	if err == nil || strings.Contains(err.Error(), "request id: ") {
		t.Fatalf("a mixed answer is not claimed as staged: %v", err)
	}
}

// Unchanged paths: a server with the switches off acts in the call (every door), and a role other than OWNER is
// granted as before.
func TestActsStillHappenInTheCallWhenTheServerDoesNotStage3936(t *testing.T) {
	user := orgUserJSON
	for _, tc := range []struct {
		name, op, answer, want string
		args                   []string
	}{
		{"token", "CreateUserApiKey", `{"data":{"createUserApiKey":{"rawKey":"hdr_user_secret123","userApiKey":` + apiKeyJSON + `}}}`, "hdr_user_secret123", []string{"auth", "token", "create"}},
		{"delete", "DeleteUser", `{"data":{"deleteUser":true}}`, "Deleted your account", []string{"user", "delete", "--yes"}},
		{"add OWNER, switches off", "AddOrgMember", `{"data":{"addOrgMember":{"id":"m1","role":"OWNER","user":` + user + `}}}`, "added", []string{"org", "member", "add", "acme.com", "--user", "u", "--role", "OWNER"}},
		{"add ADMIN", "AddOrgMember", `{"data":{"addOrgMember":{"id":"m1","role":"ADMIN","user":` + user + `}}}`, "added", []string{"org", "member", "add", "acme.com", "--user", "u", "--role", "ADMIN"}},
		{"set-role READER", "UpdateOrgMember", `{"data":{"updateOrgMember":{"id":"m1","role":"READER","user":` + user + `}}}`, "set", []string{"org", "member", "set-role", "acme.com", "--user", "u", "--role", "READER"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, _, err := runDoor3936(t, tc.answer, tc.op, tc.args, false)
			if err != nil || !strings.Contains(out, tc.want) {
				t.Fatalf("acts in the call: err=%v out=%q", err, out)
			}
		})
	}
}

// hadron-server#7225 (head 8e9bfc05): deleteUser answers SOLE_ORG_OWNER BEFORE staging, with the organizations that
// block it. No passkey step is shown: the refusal is the server's own, with nothing staged.
func TestUserDeleteSoleOrgOwnerShowsNoPasskeyStep3936(t *testing.T) {
	answer := refusal3936("deleteUser", "SOLE_ORG_OWNER", `,"organizations":[{"id":"org1","name":"Acme"}]`)
	out, _, err := runDoor3936(t, answer, "DeleteUser", []string{"user", "delete", "--yes"}, false)
	if err == nil || out != "" {
		t.Fatalf("a refusal with nothing on stdout: out=%q err=%v", out, err)
	}
	for _, bad := range []string{"pending", "request id", "link:", "passkey"} {
		if strings.Contains(err.Error(), bad) {
			t.Errorf("no confirmation step is shown for a sole-owner block: %q in %q", bad, err.Error())
		}
	}
	if !strings.Contains(err.Error(), "server words") {
		t.Errorf("the server's own refusal is shown: %q", err.Error())
	}
	if env := renderJSON3315(t, err); env["serverCode"] != "SOLE_ORG_OWNER" {
		t.Errorf("--json carries the code: %v", env)
	}
}
