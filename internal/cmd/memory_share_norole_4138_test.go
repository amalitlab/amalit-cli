package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4138 (server#7258): `memory share set-role` takes --ends-at or
// --clear-ends-at without --role, and then sends no role at all, so a role
// changed meanwhile is not overwritten with one read earlier.

const setRoleOp4138 = "UpdateMemoryShareRole"

func setRoleResponses4138() map[string]string {
	return map[string]string{"GetUser": shareUser3996, setRoleOp4138: shareWrite3996("updateMemoryShareRole", shareNoEnd)}
}

func TestShareSetRoleWithoutRoleSendsNoRole4138(t *testing.T) {
	cases := []struct {
		name    string
		flags   []string
		wantEnd string
	}{
		{"ends-at", []string{"--ends-at", shareFuture}, `"` + shareFuture + `"`},
		{"clear-ends-at", []string{"--clear-ends-at"}, `null`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			captured, _, err := runShare3996(t, setRoleResponses4138(),
				append([]string{"set-role", shareMem3996, "--grantee", "usr1"}, c.flags...)...)
			if err != nil {
				t.Fatalf("execute: %v", err)
			}
			var vars map[string]json.RawMessage
			if err := json.Unmarshal(captured[setRoleOp4138], &vars); err != nil {
				t.Fatalf("no %s call: %v", setRoleOp4138, err)
			}
			if role, present := vars["role"]; present {
				t.Errorf("role must be absent, got %s", role)
			}
			if got := string(vars["endsAt"]); got != c.wantEnd {
				t.Errorf("endsAt = %s, want %s", got, c.wantEnd)
			}
		})
	}
}

func TestShareSetRoleWithRoleStillSendsIt4138(t *testing.T) {
	captured, _, err := runShare3996(t, setRoleResponses4138(), "set-role", shareMem3996, "--grantee", "usr1", "--role", "writer")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var vars map[string]json.RawMessage
	if err := json.Unmarshal(captured[setRoleOp4138], &vars); err != nil {
		t.Fatal(err)
	}
	if string(vars["role"]) != `"writer"` {
		t.Errorf("role = %s, want \"writer\"", vars["role"])
	}
	if _, present := vars["endsAt"]; present {
		t.Errorf("endsAt must be absent, got %s", vars["endsAt"])
	}
}

// None of --role, --ends-at, --clear-ends-at is a usage error before any
// request, naming all three. --clear-ends-at=false changes nothing, so it is none.
func TestShareSetRoleNeedsSomethingToChange4138(t *testing.T) {
	for name, extra := range map[string][]string{"nothing": nil, "clear=false": {"--clear-ends-at=false"}} {
		t.Run(name, func(t *testing.T) {
			captured, _, err := runShare3996(t, setRoleResponses4138(),
				append([]string{"set-role", shareMem3996, "--grantee", "usr1"}, extra...)...)
			if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("want a usage error, got %v", err)
			}
			for _, flag := range []string{"--role", "--ends-at", "--clear-ends-at"} {
				if !strings.Contains(err.Error(), flag) {
					t.Errorf("the refusal must name %s: %v", flag, err)
				}
			}
			if len(captured) != 0 {
				t.Errorf("nothing may be sent, got %v", captured)
			}
		})
	}
}

func TestShareSetRoleBadRoleStillRefusedLocally4138(t *testing.T) {
	captured, _, err := runShare3996(t, setRoleResponses4138(), "set-role", shareMem3996, "--grantee", "usr1", "--role", "admin", "--ends-at", shareFuture)
	if err == nil || exitCodeFor(err) != exitcode.Usage || len(captured) != 0 {
		t.Fatalf("want a local usage error and no request, got %v %v", err, captured)
	}
}

// A server older than server#7258 still requires role and refuses the call with
// a validation error. The CLI says so and what to do; it never fills in a role
// it read earlier.
func TestShareSetRoleOlderServerRefusal4138(t *testing.T) {
	// Both forms an older server gives: the variable-position error is what it
	// answers this operation (a nullable $role passed to role: MemoryShareRole!).
	for name, msg := range map[string]string{
		"variable position": `Variable \"$role\" of type \"MemoryShareRole\" used in position expecting type \"MemoryShareRole!\".`,
		"argument required": `Field \"updateMemoryShareRole\" argument \"role\" of type \"MemoryShareRole!\" is required, but it was not provided.`,
	} {
		t.Run(name, func(t *testing.T) { olderServerRefusal4138(t, msg) })
	}
}

func olderServerRefusal4138(t *testing.T, msg string) {
	refusal := `{"errors":[{"message":"` + msg + `","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	responses := map[string]string{"GetUser": shareUser3996, setRoleOp4138: refusal}
	captured, out, err := runShare3996(t, responses, "set-role", shareMem3996, "--grantee", "usr1", "--ends-at", shareFuture)
	if err == nil || exitCodeFor(err) != exitcode.Usage {
		t.Fatalf("want a usage-class refusal, got %v", err)
	}
	for _, want := range []string{"older server", "--role"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the message must mention %q: %v", want, err)
		}
	}
	if out != "" {
		t.Errorf("no receipt may be printed, got %q", out)
	}
	var vars map[string]json.RawMessage
	if err := json.Unmarshal(captured[setRoleOp4138], &vars); err != nil {
		t.Fatalf("no %s call: %v", setRoleOp4138, err)
	}
	if role, present := vars["role"]; present {
		t.Errorf("the one request must carry no role, got %s", role)
	}
}

// An empty --role is a value, not an absent flag: refused locally, nothing sent.
func TestShareSetRoleEmptyRoleRefused4138(t *testing.T) {
	captured, _, err := runShare3996(t, setRoleResponses4138(), "set-role", shareMem3996, "--grantee", "usr1", "--role", "", "--ends-at", shareFuture)
	if err == nil || exitCodeFor(err) != exitcode.Usage || len(captured) != 0 {
		t.Fatalf("want a local usage error and no request, got %v %v", err, captured)
	}
}

// The end-time flags still contradict each other without a role, and a role
// beside --clear-ends-at sends both.
func TestShareSetRoleEndFlagCombinations4138(t *testing.T) {
	captured, _, err := runShare3996(t, setRoleResponses4138(), "set-role", shareMem3996, "--grantee", "usr1", "--ends-at", shareFuture, "--clear-ends-at")
	if err == nil || exitCodeFor(err) != exitcode.Usage || len(captured) != 0 {
		t.Fatalf("want a local usage error and no request, got %v %v", err, captured)
	}
	captured, _, err = runShare3996(t, setRoleResponses4138(), "set-role", shareMem3996, "--grantee", "usr1", "--role", "reader", "--clear-ends-at")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var vars map[string]json.RawMessage
	if err := json.Unmarshal(captured[setRoleOp4138], &vars); err != nil {
		t.Fatal(err)
	}
	if string(vars["role"]) != `"reader"` || string(vars["endsAt"]) != `null` {
		t.Errorf("role=%s endsAt=%s, want \"reader\" and null", vars["role"], vars["endsAt"])
	}
}

// Another validation refusal on a no-role call is not read as "older server".
func TestShareSetRoleOtherValidationRefusalKeepsItsMapping4138(t *testing.T) {
	refusal := `{"errors":[{"message":"Variable \"$endsAt\" got invalid value.","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	_, _, err := runShare3996(t, map[string]string{"GetUser": shareUser3996, setRoleOp4138: refusal},
		"set-role", shareMem3996, "--grantee", "usr1", "--ends-at", shareFuture)
	if err == nil || strings.Contains(err.Error(), "older server") {
		t.Fatalf("must not be reported as an older server: %v", err)
	}
}

// The older-server message is recognised narrowly: a role error beside another
// error, a refusal when --role was given, and a role validation error that is
// not "required" all keep their own mapping.
func TestShareSetRoleOlderServerDetectionIsNarrow4138(t *testing.T) {
	req := `{"message":"Field \"updateMemoryShareRole\" argument \"role\" of type \"MemoryShareRole!\" is required, but it was not provided.","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`
	other := `{"message":"Cannot query field \"nope\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`
	notRequired := `{"message":"Unknown argument \"role\" on field \"Mutation.updateMemoryShareRole\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`
	cases := []struct {
		name string
		body string
		args []string
	}{
		{"role error plus another error", `{"errors":[` + req + `,` + other + `]}`, []string{"--ends-at", shareFuture}},
		{"role was given", `{"errors":[` + req + `]}`, []string{"--role", "reader", "--ends-at", shareFuture}},
		{"role validation error that is not required", `{"errors":[` + notRequired + `]}`, []string{"--ends-at", shareFuture}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := runShare3996(t, map[string]string{"GetUser": shareUser3996, setRoleOp4138: c.body},
				append([]string{"set-role", shareMem3996, "--grantee", "usr1"}, c.args...)...)
			if err == nil || strings.Contains(err.Error(), "older server") {
				t.Fatalf("must not be reported as an older server: %v", err)
			}
		})
	}
}
