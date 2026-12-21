package cmd

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#4182 (hadron-server#7504, cor:dmo:040:03): `user get` reads the server's organizationMembershipsWithheld
// flag instead of inferring from who is asking. The flag decides when the server offers it; a server without it is
// read as before (the inference), and no other validation refusal reads as "an older server".

const (
	// A server that predates the flag refuses the flag's document by validation, naming only that field.
	withheldRefused4182 = `{"errors":[{"message":"Cannot query field \"organizationMembershipsWithheld\" on type \"User\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
)

func withheldAnswer4182(list string, withheld bool) string {
	w := "false"
	if withheld {
		w = "true"
	}
	return `{"data":{"user":{"id":"usr1","organizationMembershipsWithheld":` + w + `,"organizationMemberships":` + list + `}}}`
}

// The five withheld cases the server names (an App key, a run, a worker session, another person's profile, an admin acting
// as someone else) all reach the CLI as the same answer: an empty list and the flag true. The CLI no longer asks who the
// caller is, so none of them can read as "none".
func TestUserGetWithheldFlagTrueIsNotShownToYou4182(t *testing.T) {
	for _, withheldCase := range []string{"an App key", "a run", "a worker session", "another person's profile", "an admin acting as someone else"} {
		t.Run(withheldCase, func(t *testing.T) {
			resp := func() map[string]string {
				return map[string]string{"UserOrganizationMembershipsWithheld": withheldAnswer4182(`[]`, true)}
			}
			_, out, err := runUserGet3921(t, resp(), "ada")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, "organizations: not shown to you") || strings.Contains(out, "organizations: none") {
				t.Errorf("a withheld list must read as not shown to you:\n%s", out)
			}
			_, out, err = runUserGet3921(t, resp(), "ada", "--json")
			if err != nil {
				t.Fatal(err)
			}
			got := jsonOf3921(t, out)
			if got["organizationMembershipsWithheld"] != true {
				t.Errorf("--json lacks organizationMembershipsWithheld: true: %v", got)
			}
			if list, ok := got["organizationMemberships"].([]any); !ok || len(list) != 0 {
				t.Errorf("organizationMemberships must be [], got %#v", got["organizationMemberships"])
			}
		})
	}
}

// A shown, genuinely empty list (a person's own record, a platform admin): "none", flag false.
func TestUserGetWithheldFlagFalseEmptyIsNone4182(t *testing.T) {
	resp := func() map[string]string {
		return map[string]string{"UserOrganizationMembershipsWithheld": withheldAnswer4182(`[]`, false)}
	}
	_, out, err := runUserGet3921(t, resp(), "ada")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "organizations: none") || strings.Contains(out, "not shown to you") {
		t.Errorf("a shown empty list reads none:\n%s", out)
	}
	_, out, err = runUserGet3921(t, resp(), "ada", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonOf3921(t, out); got["organizationMembershipsWithheld"] != false {
		t.Errorf("--json must carry organizationMembershipsWithheld: false (a pointer to false is emitted, not omitted): %v", got)
	}
}

// A shown list prints its rows as before, and the existing keys are untouched.
func TestUserGetWithheldFlagFalseWithRowsPrintsThem4182(t *testing.T) {
	_, out, err := runUserGet3921(t, map[string]string{"UserOrganizationMembershipsWithheld": withheldAnswer4182(acmeBeta3921, false)}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Acme (hrn:org:acme.com)  MEMBER", "Beta (hrn:org:beta.org)  ADMIN"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
}

// The flag decides, not the caller: the read does not ask who the caller is or about impersonation, and sends the flag.
func TestUserGetWithFlagDoesNotAskWhoTheCallerIs4182(t *testing.T) {
	captured, _, err := runUserGet3921(t, map[string]string{"UserOrganizationMembershipsWithheld": withheldAnswer4182(`[]`, true)}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if _, asked := captured["UserOrganizationMemberships"]; asked {
		t.Error("the fallback read ran against a server that has the flag")
	}
	for op, query := range api4182Queries(t) {
		if op == "UserOrganizationMembershipsWithheld" && (strings.Contains(query, "me {") || strings.Contains(query, "authContext") || !strings.Contains(query, "organizationMembershipsWithheld")) {
			t.Errorf("the flag's operation must select the flag and not me/authContext:\n%s", query)
		}
	}
}

// A server without the flag: the fallback holds (today's inference), no error reaches the user, and --json carries no
// guess presented as the server's word.
func TestUserGetOnAServerWithoutTheFlagFallsBack4182(t *testing.T) {
	ada := `{"id":"usr1","roles":["CONTRIBUTOR"]}`
	resp := func(me string) map[string]string {
		return map[string]string{
			"UserOrganizationMembershipsWithheld": withheldRefused4182,
			"UserOrganizationMemberships":         membershipsAnswer3921(`[]`, me, false),
		}
	}
	// Self: "none".
	_, out, err := runUserGet3921(t, resp(ada), "ada")
	if err != nil || !strings.Contains(out, "organizations: none") {
		t.Fatalf("self, empty, old server: err=%v\n%s", err, out)
	}
	// Someone else (not an admin): not shown.
	_, out, err = runUserGet3921(t, resp(`{"id":"usr9","roles":["CONTRIBUTOR"]}`), "ada")
	if err != nil || !strings.Contains(out, "organizations: not shown to you") {
		t.Fatalf("other, empty, old server: err=%v\n%s", err, out)
	}
	_, out, err = runUserGet3921(t, resp(ada), "ada", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if e := json.Unmarshal([]byte(out), &got); e != nil {
		t.Fatal(e)
	}
	if _, has := got["organizationMembershipsWithheld"]; has {
		t.Errorf("a server without the flag must not yield a flag key: %s", out)
	}
}

// Another validation refusal (a different field, or the flag's refusal mixed with another error) is NOT "an older server":
// it is the user's error, and the fallback read is never made.
func TestUserGetAnotherValidationRefusalIsNotAnOldServer4182(t *testing.T) {
	for name, refusal := range map[string]string{
		"another field":      `{"errors":[{"message":"Cannot query field \"somethingElse\" on type \"User\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"the flag and other": `{"errors":[{"message":"Cannot query field \"organizationMembershipsWithheld\" on type \"User\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"somethingElse\" on type \"User\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"a business refusal": `{"errors":[{"message":"nope","extensions":{"code":"FORBIDDEN"}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			captured, out, err := runUserGet3921(t, map[string]string{
				"UserOrganizationMembershipsWithheld": refusal,
				"UserOrganizationMemberships":         membershipsAnswer3921(`[]`, `{"id":"usr1","roles":["CONTRIBUTOR"]}`, false),
			}, "ada")
			if err == nil {
				t.Fatalf("a refusal that is not the flag's must fail the command; out=%s", out)
			}
			if _, asked := captured["UserOrganizationMemberships"]; asked {
				t.Error("the fallback read ran for a refusal that is not an older server")
			}
		})
	}
}

// A server older than the list itself refuses the flag's document for BOTH fields: still the clear exit 2, nothing printed.
func TestUserGetOnAServerWithoutTheListRefusesClearly4182(t *testing.T) {
	both := `{"errors":[` +
		`{"message":"Cannot query field \"organizationMembershipsWithheld\" on type \"User\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},` +
		`{"message":"Cannot query field \"organizationMemberships\" on type \"User\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	_, out, err := runUserGet3921(t, map[string]string{"UserOrganizationMembershipsWithheld": both}, "ada")
	if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "does not list organization memberships") {
		t.Fatalf("want the exit-2 older-server refusal, got %v", err)
	}
	if strings.Contains(out, "organizations") {
		t.Errorf("nothing may be printed: %q", out)
	}
}

// A user the server does not show is not-found on the flag's read too.
func TestUserGetWithFlagUnknownUserIsNotFound4182(t *testing.T) {
	_, _, err := runUserGet3921(t, map[string]string{
		"GetUser":                             `{"data":{"user":null}}`,
		"SearchUsers":                         `{"data":{"users":{"total":0,"items":[]}}}`,
		"UserOrganizationMembershipsWithheld": `{"data":{"user":null}}`,
	}, "nobody")
	if err == nil || exitCodeFor(err) != exitcode.NotFound {
		t.Fatalf("want not-found, got %v", err)
	}
}

// api4182Queries returns each generated operation's query text by name.
func api4182Queries(t *testing.T) map[string]string {
	t.Helper()
	src, err := os.ReadFile("../api/gen/generated.go")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range regexp.MustCompile("(?s)const (\\w+)_Operation = `(.*?)`").FindAllStringSubmatch(string(src), -1) {
		out[m[1]] = m[2]
	}
	return out
}
