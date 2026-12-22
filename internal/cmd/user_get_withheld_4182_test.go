package cmd

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
	answer := map[string]string{"UserOrganizationMembershipsWithheld": withheldAnswer4182(`[]`, true)}
	for _, withheldCase := range []string{"an App key", "a run", "a worker session", "another person's profile", "an admin acting as someone else"} {
		t.Run(withheldCase, func(t *testing.T) {
			_, out, err := runUserGet3921(t, maps.Clone(answer), "ada")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, "organizations: not shown to you") || strings.Contains(out, "organizations: none") {
				t.Errorf("a withheld list must read as not shown to you:\n%s", out)
			}
			_, out, err = runUserGet3921(t, maps.Clone(answer), "ada", "--json")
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
// The request bodies are captured as sent, so the check is on what the command asked, not on a file.
func TestUserGetWithFlagDoesNotAskWhoTheCallerIs4182(t *testing.T) {
	sent := map[string]string{}
	var mu sync.Mutex
	gql := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OperationName string `json:"operationName"`
			Query         string `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		sent[body.OperationName] = body.Query
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch body.OperationName {
		case "GetUser":
			_, _ = w.Write([]byte(`{"data":{"user":` + adaUser3921 + `}}`))
		case "UserOrganizationMembershipsWithheld":
			_, _ = w.Write([]byte(withheldAnswer4182(`[]`, true)))
		default:
			_, _ = w.Write([]byte(`{"data":null}`))
		}
	}))
	defer gql.Close()
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"user", "get", "ada", "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if _, asked := sent["UserOrganizationMemberships"]; asked {
		t.Error("the fallback read ran against a server that has the flag")
	}
	query, ok := sent["UserOrganizationMembershipsWithheld"]
	if !ok {
		t.Fatalf("the flag's operation was not sent: %v", sent)
	}
	if strings.Contains(query, "me {") || strings.Contains(query, "authContext") || !strings.Contains(query, "organizationMembershipsWithheld") {
		t.Errorf("the flag's operation must select the flag and not me/authContext:\n%s", query)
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

// runUserGetServing4316 runs `user get` against a server that answers each operation by name, a hijack-and-close
// standing for a request that never got an answer. It returns stdout, stderr and the error.
func runUserGetServing4316(t *testing.T, answers map[string]string, dropped map[string]bool, args ...string) (string, string, error) {
	t.Helper()
	gql := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OperationName string `json:"operationName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if dropped[body.OperationName] {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if answer, ok := answers[body.OperationName]; ok {
			_, _ = w.Write([]byte(answer))
			return
		}
		_, _ = w.Write([]byte(`{"data":null}`))
	}))
	t.Cleanup(gql.Close)
	f, out := testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"user", "get"}, args...), "--server", gql.URL))
	err := root.Execute()
	if err != nil {
		renderError(f, err) // what main does with the error: the message goes to stderr
	}
	return out.String(), errOut.String(), err
}

// hadron-cli#4316 item 6 (cor:dmo:040:03, cor:api:220:01). The old server's fallback read fails after the flag's read
// was refused as unknown: a request with no answer is exit 7, the mapped message on stderr, nothing on stdout (an
// unread list is never presented as an empty one).
func TestUserGetFallbackReadFailingIsUnavailable4316(t *testing.T) {
	out, errOut, err := runUserGetServing4316(t,
		map[string]string{
			"GetUser":                             `{"data":{"user":` + adaUser3921 + `}}`,
			"UserOrganizationMembershipsWithheld": withheldRefused4182,
		},
		map[string]bool{"UserOrganizationMemberships": true}, "ada")
	if err == nil || exitCodeFor(err) != exitcode.Unavailable {
		t.Fatalf("want exit %d, got %v", exitcode.Unavailable, err)
	}
	if out != "" {
		t.Errorf("nothing may reach stdout: %q", out)
	}
	if !strings.Contains(errOut, "the connection dropped while reading the server's answer") {
		t.Errorf("stderr lacks the mapped transport message: %q", errOut)
	}
}

// Impersonation seen through the fallback: an old server, the request an impersonation. Exit 0, "not shown to you",
// and --json has [] with no organizationMembershipsWithheld key (the flag is the server's statement; it made none).
func TestUserGetImpersonationViaFallbackIsNotShown4316(t *testing.T) {
	answers := map[string]string{
		"GetUser":                             `{"data":{"user":` + adaUser3921 + `}}`,
		"UserOrganizationMembershipsWithheld": withheldRefused4182,
		"UserOrganizationMemberships":         membershipsAnswer3921(`[]`, `{"id":"usr1","roles":["OWNER"]}`, true),
	}
	out, _, err := runUserGetServing4316(t, answers, nil, "ada")
	if err != nil || !strings.Contains(out, "organizations: not shown to you") || strings.Contains(out, "organizations: none") {
		t.Fatalf("impersonation must read as not shown to you: err=%v\n%s", err, out)
	}
	out, _, err = runUserGetServing4316(t, answers, nil, "ada", "--json")
	if err != nil {
		t.Fatal(err)
	}
	got := jsonOf3921(t, out)
	if list, ok := got["organizationMemberships"].([]any); !ok || len(list) != 0 {
		t.Errorf("organizationMemberships must be [], got %#v", got["organizationMemberships"])
	}
	if _, has := got["organizationMembershipsWithheld"]; has {
		t.Errorf("a server without the flag must not yield a flag key: %s", out)
	}
}

// A null user on the fallback read is not-found (exit 4) with the message that does not say whether the user is absent
// or hidden.
func TestUserGetFallbackNilUserIsNotFound4316(t *testing.T) {
	out, _, err := runUserGetServing4316(t, map[string]string{
		"GetUser":                             `{"data":{"user":` + adaUser3921 + `}}`,
		"UserOrganizationMembershipsWithheld": withheldRefused4182,
		"UserOrganizationMemberships":         `{"data":{"user":null,"me":null,"authContext":null}}`,
	}, nil, "ada")
	if err == nil || exitCodeFor(err) != exitcode.NotFound || !strings.Contains(err.Error(), "user not found (the ref given is not shown)") {
		t.Fatalf("want exit 4 with the not-shown message, got %v", err)
	}
	if out != "" {
		t.Errorf("nothing may reach stdout: %q", out)
	}
}
