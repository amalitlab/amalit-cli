package cmd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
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

// cli#4141: a REQUIRED answer with no request id is not read as "this caller can never confirm" (the server has its own
// code for that). It offers nothing: a plain refusal that says nothing is open, no link, nothing opened.
func TestPasskeyConfirmationWithoutAnIDStagedNothing3936(t *testing.T) {
	for _, d := range confirmDoors3936 {
		t.Run(d.name, func(t *testing.T) {
			_, calls, err := runDoor3936(t, refusal3936(d.field, "PASSKEY_CONFIRMATION_REQUIRED", `,"ceremonyUrl":`+mustJSON2631(confirmURL3936)), d.op, d.args, false)
			if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("exit=%d want %d: %v", exitCodeFor(err), exitcode.Usage, err)
			}
			if !strings.Contains(err.Error(), "Nothing was done") || !strings.Contains(err.Error(), "sent no request") {
				t.Errorf("plain refusal: %q", err.Error())
			}
			for _, bad := range []string{"request id", "link:", confirmURL3936, "cannot give a passkey confirmation", "impersonat", "worker session"} {
				if strings.Contains(err.Error(), bad) {
					t.Errorf("nothing is offered and the caller is not diagnosed: found %q in %q", bad, err.Error())
				}
			}
			if got := opsOf2631(calls); len(got) != 1 {
				t.Errorf("one call: %v", got)
			}
			if env := renderJSON3315(t, err); env["serverCode"] != "PASSKEY_CONFIRMATION_REQUIRED" {
				t.Errorf("--json carries the code: %v", env)
			}
		})
	}
}

// cli#4141 (hadron-server#7269, cor:aut:040): a caller that can never confirm is refused PASSKEY_CONFIRMATION_UNAVAILABLE
// with one reason. Each reason renders its own words at every door, exits 8, offers no link and opens no browser, and
// --json carries the code and the reason.
func TestPasskeyConfirmationUnavailable4141(t *testing.T) {
	reasons := []struct{ reason, words string }{
		{"IMPERSONATION", "impersonating"},
		{"RUN", "from a run"},
		{"WORKER_SESSION", "worker session"},
		{"APP_KEY", "App key"},
	}
	for _, d := range confirmDoors3936 {
		for _, r := range reasons {
			t.Run(d.name+"/"+r.reason, func(t *testing.T) {
				out, calls, err := runDoor3936(t, refusal3936(d.field, "PASSKEY_CONFIRMATION_UNAVAILABLE", `,"reason":"`+r.reason+`"`), d.op, d.args, false)
				if err == nil || out != "" || exitCodeFor(err) != exitcode.Forbidden {
					t.Fatalf("exit=%d want %d out=%q err=%v", exitCodeFor(err), exitcode.Forbidden, out, err)
				}
				for _, want := range []string{r.words, "cannot give a passkey confirmation", "none can be offered", "Nothing was done"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("missing %q in %q", want, err.Error())
					}
				}
				for _, bad := range []string{"link:", "request id", "http", "Open the link", "pending"} {
					if strings.Contains(err.Error(), bad) {
						t.Errorf("no ceremony is offered: found %q in %q", bad, err.Error())
					}
				}
				if got := opsOf2631(calls); len(got) != 1 || got[0] != d.op {
					t.Errorf("one call, nothing completed: %v", got)
				}
				env := renderJSON3315(t, err)
				if env["serverCode"] != "PASSKEY_CONFIRMATION_UNAVAILABLE" || env["reason"] != r.reason || env["code"] != float64(exitcode.Forbidden) {
					t.Errorf("--json carries the code and the reason: %v", env)
				}
				for _, k := range []string{"requestId", "ceremonyUrl"} {
					if _, has := env[k]; has {
						t.Errorf("nothing was staged, so no %s: %v", k, env)
					}
				}
			})
		}
	}
}

// An unknown or missing reason still refuses with no ceremony (the set is not closed against a later kind of caller),
// and a request or link riding on the answer is never offered: the code decides, not the reason.
func TestPasskeyConfirmationUnavailableUnknownReason4141(t *testing.T) {
	// reason as sent -> the generic text ("did not say why") and the --json reason exactly as sent ("" = key absent)
	cases := []struct{ name, extra, wantJSON string }{
		{"unknown", `,"reason":"SERVICE_TOKEN"`, "SERVICE_TOKEN"},
		{"missing", ``, ""},
		{"empty", `,"reason":""`, ""},
		{"padded is not a known reason", `,"reason":" RUN "`, " RUN "},
		{"lower case is not a known reason", `,"reason":"run"`, "run"},
		{"non-string", `,"reason":7`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := confirmDoors3936[0]
			_, _, err := runDoor3936(t, refusal3936(d.field, "PASSKEY_CONFIRMATION_UNAVAILABLE", c.extra), d.op, d.args, false)
			if err == nil || exitCodeFor(err) != exitcode.Forbidden {
				t.Fatalf("exit=%d want %d: %v", exitCodeFor(err), exitcode.Forbidden, err)
			}
			for _, want := range []string{"cannot give a passkey confirmation", "did not say why", "Nothing was done"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("generic refusal missing %q: %q", want, err.Error())
				}
			}
			for _, bad := range []string{"link:", "request id", "SERVICE_TOKEN", "impersonating", "worker session", "App key", "from a run"} {
				if strings.Contains(err.Error(), bad) {
					t.Errorf("nothing offered, nothing guessed: found %q in %q", bad, err.Error())
				}
			}
			env := renderJSON3315(t, err)
			if env["serverCode"] != "PASSKEY_CONFIRMATION_UNAVAILABLE" {
				t.Errorf("--json carries the code: %v", env)
			}
			if got, has := env["reason"]; c.wantJSON == "" && has || c.wantJSON != "" && got != c.wantJSON {
				t.Errorf("--json reason: got %v (present=%v) want %q", got, has, c.wantJSON)
			}
		})
	}
}

// The code decides, not the reason: a request id and link riding on the unavailable answer are never offered, and the
// reason it names is still rendered.
func TestPasskeyConfirmationUnavailableIgnoresARequest4141(t *testing.T) {
	d := confirmDoors3936[0]
	extra := `,"reason":"RUN","requestId":"` + confirmID3936 + `","ceremonyUrl":` + mustJSON2631(confirmURL3936)
	_, _, err := runDoor3936(t, refusal3936(d.field, "PASSKEY_CONFIRMATION_UNAVAILABLE", extra), d.op, d.args, false)
	if err == nil || exitCodeFor(err) != exitcode.Forbidden || !strings.Contains(err.Error(), "from a run") {
		t.Fatalf("refused with the reason: exit=%d %v", exitCodeFor(err), err)
	}
	for _, bad := range []string{"link:", "request id", confirmURL3936, confirmID3936} {
		if strings.Contains(err.Error(), bad) {
			t.Errorf("no ceremony: found %q in %q", bad, err.Error())
		}
	}
	env := renderJSON3315(t, err)
	for _, k := range []string{"requestId", "ceremonyUrl"} {
		if _, has := env[k]; has {
			t.Errorf("no %s is carried: %v", k, env)
		}
	}
}

// A control or format character in the reason is neutralised in the --json text like any server string, and never
// reaches the message.
func TestPasskeyConfirmationUnavailableControlReason4141(t *testing.T) {
	d := confirmDoors3936[0]
	_, _, err := runDoor3936(t, refusal3936(d.field, "PASSKEY_CONFIRMATION_UNAVAILABLE", `,"reason":"\u202eevil"`), d.op, d.args, false)
	if err == nil || strings.Contains(err.Error(), "\u202e") || strings.Contains(err.Error(), "evil") {
		t.Fatalf("not echoed: %v", err)
	}
	if env := renderJSON3315(t, err); strings.Contains(env["reason"].(string), "\u202e") {
		t.Errorf("neutralised in the envelope: %q", env["reason"])
	}
}

// A REQUIRED answer that does carry a request still offers it; the new code did not change that.
func TestPasskeyConfirmationRequiredStillOffersTheLink4141(t *testing.T) {
	d := confirmDoors3936[0]
	_, _, err := runDoor3936(t, staged3936(d.field), d.op, d.args, false)
	if err == nil || exitCodeFor(err) != exitcode.Conflict || !strings.Contains(err.Error(), "link: "+confirmURL3936) {
		t.Fatalf("still staged: exit=%d %v", exitCodeFor(err), err)
	}
}

// The unavailable code in a mixed envelope proves nothing about what the server did, so it is not claimed.
func TestPasskeyConfirmationUnavailableMixedEnvelopeNotClaimed4141(t *testing.T) {
	d := confirmDoors3936[0]
	answer := `{"errors":[{"message":"a","path":["createUserApiKey"],"extensions":{"code":"PASSKEY_CONFIRMATION_UNAVAILABLE","reason":"RUN"}},{"message":"b","path":["createUserApiKey"],"extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`
	_, _, err := runDoor3936(t, answer, d.op, d.args, false)
	if err == nil || strings.Contains(err.Error(), "cannot give a passkey confirmation") || strings.Contains(err.Error(), "Nothing was done") {
		t.Fatalf("not claimed: %v", err)
	}
	if env := renderJSON3315(t, err); env["code"] == float64(exitcode.Forbidden) {
		t.Errorf("a mixed envelope keeps the generic mapping, not the refusal's exit: %v", env)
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

// cli#4210: the no-request-id refusal says nothing will be retried into success and points a caller who can never
// confirm at signing in as themselves; "Run it again" must not come back (an older server answers such a caller this
// way, and a retry never helps them).
func TestPasskeyConfirmationWithoutAnIDWordingPinned4210(t *testing.T) {
	for _, d := range confirmDoors3936 {
		t.Run(d.name, func(t *testing.T) {
			_, _, err := runDoor3936(t, refusal3936(d.field, "PASSKEY_CONFIRMATION_REQUIRED", ``), d.op, d.args, false)
			if err == nil {
				t.Fatal("expected a refusal")
			}
			if got := exitCodeFor(err); got != exitcode.Usage {
				t.Errorf("exit=%d want %d (a refusal with no request id)", got, exitcode.Usage)
			}
			text := err.Error()
			if !strings.Contains(text, "signed in as themselves") {
				t.Errorf("the sign-in guidance is gone: %q", text)
			}
			if strings.Contains(strings.ToLower(text), "run it again") {
				t.Errorf("a retry is never the advice here: %q", text)
			}
		})
	}
}

// cli#4210: the unavailable code inside a mixed envelope is refused as the generic error it is, not as the refusal:
// not exit 8, no reason in the envelope, no ceremony keys.
func TestPasskeyConfirmationUnavailableMixedEnvelopeExit4210(t *testing.T) {
	for _, d := range confirmDoors3936 {
		t.Run(d.name, func(t *testing.T) {
			answer := `{"errors":[{"message":"a","path":["` + d.field + `"],"extensions":{"code":"PASSKEY_CONFIRMATION_UNAVAILABLE","reason":"RUN"}},{"message":"b","path":["` + d.field + `"],"extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`
			_, _, err := runDoor3936(t, answer, d.op, d.args, false)
			if err == nil {
				t.Fatal("expected an error")
			}
			if got := exitCodeFor(err); got != exitcode.Error {
				t.Errorf("exit=%d want the generic %d", got, exitcode.Error)
			}
			env := renderJSON3315(t, err)
			for _, k := range []string{"reason", "requestId", "ceremonyUrl"} {
				if _, has := env[k]; has {
					t.Errorf("a mixed envelope carries no %s: %v", k, env)
				}
			}
			// cli#4354: a mixed answer carries no typed code on any door; the code is kept only when it is the whole answer.
			if env["serverCode"] == "PASSKEY_CONFIRMATION_UNAVAILABLE" {
				t.Errorf("a mixed envelope does not claim the refusal's serverCode: %v", env)
			}
		})
	}
}

// The five passkey-confirmed doors, by command path.
var passkeyHelpPaths4345 = [][]string{
	{"auth", "token", "create"},
	{"user", "delete"},
	{"org", "member", "add"},
	{"org", "member", "set-role"},
	{"org", "invite", "create"},
}

// cli#4210: what the five doors' help and agentic-usage say about the refusal is true: a pending act carries
// serverCode, requestId and ceremonyUrl; PASSKEY_CONFIRMATION_UNAVAILABLE carries serverCode and, if sent, reason; a
// confirmation-required refusal with no request id exits 2; PASSKEY_COOLING_OFF exits 8 and ACT_CONFIRMATION_LIMIT 5.
func TestPasskeyConfirmationHelpIsAccurate4210(t *testing.T) {
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	for _, path := range passkeyHelpPaths4345 {
		c, _, err := root.Find(path)
		if err != nil || c == nil {
			t.Fatalf("%v: %v", path, err)
		}
		long := strings.Join(strings.Fields(c.Long), " ")
		if strings.Contains(long, "(and reason when the server refused it)") {
			t.Errorf("%v: help says every refusal carries reason: %q", path, long)
		}
		for _, want := range []string{
			"A pending act carries serverCode, requestId and ceremonyUrl; PASSKEY_CONFIRMATION_UNAVAILABLE carries serverCode and, if sent, reason.",
			"A confirmation-required refusal with no request id exits 2",
			"PASSKEY_COOLING_OFF exits 8 and ACT_CONFIRMATION_LIMIT exits 5",
		} {
			if !strings.Contains(long, want) {
				t.Errorf("%v: help is missing %q", path, want)
			}
		}
		if strings.Contains(long, "an older server: exit 2") {
			t.Errorf("%v: help reads as if an older server sent PASSKEY_CONFIRMATION_UNAVAILABLE: %q", path, long)
		}
	}
	doc := strings.Join(strings.Fields(agentic.Doc()), " ")
	for _, want := range []string{
		"as sent, untrimmed, except that control and format characters are neutralised; the key is ABSENT when the server sent none, an empty one or one that is not a string",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("agentic-usage does not say %q", want)
		}
	}
	if strings.Contains(doc, "exactly as sent, untrimmed") {
		t.Error("agentic-usage still says reason is passed exactly as sent")
	}
}

// cli#4345: the five doors' help stays within the width of the rest of the help; columns, not bytes.
func TestPasskeyConfirmationHelpLinesAreNotWide4345(t *testing.T) {
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	for _, path := range passkeyHelpPaths4345 {
		c, _, err := root.Find(path)
		if err != nil || c == nil {
			t.Fatalf("%v: %v", path, err)
		}
		for _, line := range strings.Split(c.Long, "\n") {
			if n := utf8.RuneCountInString(line); n > 110 {
				t.Errorf("%v: line wraps far past the rest (%d columns): %q", path, n, line)
			}
		}
	}
}

// cli#4354: a 5xx envelope is one HTTP refusal, not a mixed GraphQL answer: user delete keeps its code in --json as it did.
func TestUserDeleteKeepsTheCodeOfANon200Envelope4354(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"errors":[{"message":"gateway","path":["deleteUser"],"extensions":{"code":"SOLE_ORG_OWNER"}}]}`))
	}))
	t.Cleanup(srv.Close)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"user", "delete", "--yes", "--server", srv.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected an error")
	}
	if env := renderJSON3315(t, err); env["serverCode"] != "SOLE_ORG_OWNER" {
		t.Errorf("a non-200 envelope keeps its code: %v", env)
	}
}
