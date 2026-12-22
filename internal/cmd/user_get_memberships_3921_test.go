package cmd

import (
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#3921 (hadron-server#840, QJX = A): `user get` shows a person's organization memberships.
// The server answers `[]` both for "has none" and for "not shown to you" (cor:acl:070:01), so the CLI prints
// "none" only where it can tell the list was visible, and "not shown to you" otherwise; --json carries the server's answer as is.

const (
	// the floor the issue asks the help to name: the UTC day hadron-server#6757 (User.organizationMemberships) merged to main.
	memberships3921Floor = "2026-12-16"

	adaUser3921 = `{"id":"usr1","urn":"hrn:user:ada","name":"Ada","email":"ada@acme.com","handle":"ada","githubUsername":null,"roles":["CONTRIBUTOR"]}`

	acmeBeta3921 = `[{"role":"MEMBER","organization":{"id":"org1","urn":"hrn:org:acme.com","name":"Acme"}},` +
		`{"role":"ADMIN","organization":{"id":"org2","urn":"hrn:org:beta.org","name":"Beta"}}]`
)

// membershipsAnswer3921 is the answer of the memberships read: the target's list as the server gave it, who the caller is
// (`me`, null for an App key) and whether the request runs under impersonation.
func membershipsAnswer3921(list, me string, impersonating bool) string {
	imp := "null"
	if impersonating {
		imp = `{"sessionId":"ses1"}`
	}
	return `{"data":{"user":{"id":"usr1","organizationMemberships":` + list + `},"me":` + me + `,"authContext":{"impersonation":` + imp + `}}}`
}

func runUserGet3921(t *testing.T, responses map[string]string, args ...string) (map[string]json.RawMessage, string, error) {
	t.Helper()
	if _, ok := responses["GetUser"]; !ok {
		responses["GetUser"] = `{"data":{"user":` + adaUser3921 + `}}`
	}
	// hadron-cli#4182: the command asks the flag's operation first. These tests drive the FALLBACK read of a server
	// that predates the flag, so that operation is refused by validation unless a test answers it.
	if _, ok := responses["UserOrganizationMembershipsWithheld"]; !ok {
		responses["UserOrganizationMembershipsWithheld"] = withheldRefused4182
	}
	gql, captured := captureGraphQL(t, responses)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"user", "get"}, args...), "--server", gql.URL))
	err := root.Execute()
	return captured, out.String(), err
}

func jsonOf3921(t *testing.T, out string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, out)
	}
	return m
}

// Acceptance 1 and 2. Self: Ada reads herself; both organizations print with their role, and --json carries both.
func TestUserGetShowsTheMembershipsOfTheCaller3921(t *testing.T) {
	ada := `{"id":"usr1","roles":["CONTRIBUTOR"]}`
	responses := func() map[string]string {
		return map[string]string{"UserOrganizationMemberships": membershipsAnswer3921(acmeBeta3921, ada, false)}
	}
	captured, out, err := runUserGet3921(t, responses(), "ada")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Acme (hrn:org:acme.com)  MEMBER", "Beta (hrn:org:beta.org)  ADMIN"} {
		if !strings.Contains(out, want) {
			t.Errorf("text output lacks %q:\n%s", want, out)
		}
	}
	var vars map[string]any
	if err := json.Unmarshal(captured["UserOrganizationMemberships"], &vars); err != nil || vars["ref"] != "usr1" {
		t.Errorf("the read asks for the resolved id, got %v (%v)", vars, err)
	}

	_, out, err = runUserGet3921(t, responses(), "ada", "--json")
	if err != nil {
		t.Fatal(err)
	}
	m := jsonOf3921(t, out)
	list, ok := m["organizationMemberships"].([]any)
	if !ok || len(list) != 2 {
		t.Fatalf("organizationMemberships: %v", m["organizationMemberships"])
	}
	first := list[0].(map[string]any)
	org := first["organization"].(map[string]any)
	if first["role"] != "MEMBER" || org["id"] != "org1" || org["urn"] != "hrn:org:acme.com" || org["name"] != "Acme" {
		t.Errorf("first membership: %v", first)
	}
	if list[1].(map[string]any)["role"] != "ADMIN" {
		t.Errorf("second membership: %v", list[1])
	}
	// additive: every key the user record already had is still there.
	for _, k := range []string{"id", "name", "email", "handle", "githubUsername", "roles", "identityProvider", "githubId", "externalId", "externalAppId", "linkedAt"} {
		if _, ok := m[k]; !ok {
			t.Errorf("--json lost the existing key %q: %v", k, m)
		}
	}
}

// Acceptance 3 and 4 (delta 1): an empty list is "none" only where the caller may see it. A hidden list is never "none".
func TestUserGetNeverCallsAHiddenListNone3921(t *testing.T) {
	for name, tc := range map[string]struct {
		me            string
		impersonating bool
		wantNone      bool
	}{
		"self":                      {`{"id":"usr1","roles":["CONTRIBUTOR"]}`, false, true},
		"platform admin":            {`{"id":"usr9","roles":["ADMIN"]}`, false, true},
		"platform owner":            {`{"id":"usr9","roles":["CONTRIBUTOR","OWNER"]}`, false, true},
		"a stranger":                {`{"id":"usr7","roles":["CONTRIBUTOR"]}`, false, false},
		"an organization co-admin":  {`{"id":"usr8","roles":["READER"]}`, false, false},
		"no principal (an App key)": {`null`, false, false},
		// the server answers an empty list under impersonation (hadron-server#840, proposed): the caller looks like the person
		// but cannot see the list, so it is not "none".
		"self, impersonating":           {`{"id":"usr1","roles":["CONTRIBUTOR"]}`, true, false},
		"platform admin, impersonating": {`{"id":"usr9","roles":["ADMIN"]}`, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			resp := map[string]string{"UserOrganizationMemberships": membershipsAnswer3921(`[]`, tc.me, tc.impersonating)}
			_, out, err := runUserGet3921(t, resp, "ada")
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantNone && !strings.Contains(out, "organizations: none") {
				t.Errorf("a visible empty list is printed as none:\n%s", out)
			}
			if !tc.wantNone && strings.Contains(out, "organizations: —") {
				t.Errorf("a dash already means an absent field on this screen (email: —); the hidden list must say so in words:\n%s", out)
			}
			if !tc.wantNone && (strings.Contains(out, "none") || !strings.Contains(out, "organizations: not shown to you")) {
				t.Errorf("a list the caller may not see must read not-shown-to-you, never none:\n%s", out)
			}
			resp = map[string]string{"UserOrganizationMemberships": membershipsAnswer3921(`[]`, tc.me, tc.impersonating)}
			_, out, err = runUserGet3921(t, resp, "ada", "--json")
			if err != nil {
				t.Fatal(err)
			}
			list, ok := jsonOf3921(t, out)["organizationMemberships"].([]any)
			if !ok || len(list) != 0 || strings.Contains(out, "none") {
				t.Errorf("--json carries [] exactly as answered, never a none string: %s", out)
			}
		})
	}
}

// Rows the server returns are always printed, whoever the caller is: the CLI prints what the server answers and the
// visibility rule only decides what an EMPTY answer is called.
func TestUserGetPrintsWhatTheServerAnswersWhoeverAsks3921(t *testing.T) {
	resp := map[string]string{"UserOrganizationMemberships": membershipsAnswer3921(acmeBeta3921, `{"id":"usr7","roles":["CONTRIBUTOR"]}`, false)}
	_, out, err := runUserGet3921(t, resp, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Acme") || !strings.Contains(out, "Beta") {
		t.Errorf("rows the server returned are printed:\n%s", out)
	}
}

// Acceptance 6: an older server rejects the unknown field by validation; the read refuses clearly, names the floor and prints
// nothing. A business refusal, or a rejection of another field, is not read as an old server.
func TestUserGetOnAnOlderServerIsAClearRefusal3921(t *testing.T) {
	old := `{"errors":[{"message":"Cannot query field \"organizationMemberships\" on type \"User\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	_, out, err := runUserGet3921(t, map[string]string{"UserOrganizationMemberships": old}, "ada")
	if err == nil || exitCodeFor(err) != exitcode.Usage {
		t.Fatalf("want a usage refusal, got %v", err)
	}
	for _, want := range []string{"server", memberships3921Floor, "or later"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal must say %q: %v", want, err)
		}
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("nothing is printed on a refusal, got %q", out)
	}

	forbidden := `{"errors":[{"message":"no.","extensions":{"code":"FORBIDDEN"}}]}`
	_, _, err = runUserGet3921(t, map[string]string{"UserOrganizationMemberships": forbidden}, "ada")
	if err == nil || strings.Contains(err.Error(), memberships3921Floor) {
		t.Errorf("a FORBIDDEN is not an old server: %v", err)
	}
	other := `{"errors":[{"message":"Cannot query field \"somethingElse\" on type \"User\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	_, _, err = runUserGet3921(t, map[string]string{"UserOrganizationMemberships": other}, "ada")
	if err == nil || strings.Contains(err.Error(), memberships3921Floor) {
		t.Errorf("another rejected field is not this old server: %v", err)
	}
}

// The help names the floor (cor:api:220:01) and says what the line means.
func TestUserGetHelpNamesTheServerFloor3921(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"user", "get", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Needs server " + memberships3921Floor + " or later", "organizations: none", "organizations: not shown to you"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help lacks %q:\n%s", want, out.String())
		}
	}
}

// A ref the server does not show is not-found (exit 4), not an empty record.
func TestUserGetUnknownUserIsNotFound3921(t *testing.T) {
	_, _, err := runUserGet3921(t, map[string]string{
		"GetUser":                     `{"data":{"user":null}}`,
		"SearchUsers":                 `{"data":{"users":{"total":0,"items":[]}}}`,
		"UserOrganizationMemberships": `{"data":{"user":null,"me":{"id":"usr7","roles":["CONTRIBUTOR"]},"authContext":{"impersonation":null}}}`,
	}, "nobody")
	if err == nil || exitCodeFor(err) != exitcode.NotFound {
		t.Fatalf("want not-found, got %v", err)
	}
}

// Control characters in an organization name never reach the terminal.
func TestUserGetNeutralisesOrganizationNames3921(t *testing.T) {
	list := `[{"role":"MEMBER","organization":{"id":"org1","urn":"hrn:org:acme.com","name":"Ac\u001b[31mme"}}]`
	resp := map[string]string{"UserOrganizationMemberships": membershipsAnswer3921(list, `{"id":"usr1","roles":["CONTRIBUTOR"]}`, false)}
	_, out, err := runUserGet3921(t, resp, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(out, 0x1b) {
		t.Errorf("an escape byte reached the output: %q", out)
	}
}

// Acceptance 5 and delta 2: the field is requested by ONE operation, the one that prints it, and no operation that uses the
// shared UserFields fragment (org member listings, access checks, profile set, user search/set-roles/merge) selects it, so none
// of them breaks on an older server or pays for nested organizations. Read from the generated query text.
func TestOrganizationMembershipsIsRequestedByOneOperationOnly3921(t *testing.T) {
	src, err := os.ReadFile("../api/gen/generated.go")
	if err != nil {
		t.Fatal(err)
	}
	var selecting, sharedFragment []string
	for _, m := range regexp.MustCompile("(?s)const (\\w+)_Operation = `(.*?)`").FindAllStringSubmatch(string(src), -1) {
		name, text := m[1], m[2]
		if strings.Contains(text, "organizationMemberships") {
			selecting = append(selecting, name)
		}
		if strings.Contains(text, "fragment UserFields on User") {
			sharedFragment = append(sharedFragment, name)
			if strings.Contains(text, "organizationMemberships") {
				t.Errorf("%s shares the UserFields fragment and must not request organizationMemberships", name)
			}
		}
	}
	sort.Strings(selecting)
	// At least one, so the pin fails when the regex matches nothing (it would then check nothing) but not
	// when a refactor legitimately drops a user of the fragment.
	if len(sharedFragment) < 1 {
		t.Errorf("expected the shared UserFields fragment in at least one operation, found %v", sharedFragment)
	}
	// cli#4182: the flag's operation and its fallback for a server without the flag, no other.
	named := map[string]bool{}
	for _, name := range selecting {
		named[name] = true
	}
	if len(selecting) != 2 || !named["UserOrganizationMemberships"] || !named["UserOrganizationMembershipsWithheld"] {
		t.Errorf("exactly the two memberships operations request organizationMemberships, got %v", selecting)
	}
}

// --json of the other user reads is unchanged: they never asked for the list, so they must not carry a key that would read as
// "this person has none".
func TestOtherUserReadsDoNotGainTheMembershipsKey3921(t *testing.T) {
	gql, _ := captureGraphQL(t, map[string]string{
		"SearchUsers": `{"data":{"users":{"total":1,"items":[` + adaUser3921 + `]}}}`,
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"user", "search", "ada", "--json", "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "organizationMemberships") {
		t.Errorf("user search --json gained the key:\n%s", out.String())
	}
}

// A ref that only partly matches a user is refused, never narrowed to that user: the command shows a person's
// organizations, and "ad" must not silently show Ada's.
func TestUserGetRefusesAPartialMatch3921(t *testing.T) {
	captured, out, err := runUserGet3921(t, map[string]string{
		"GetUser":                     `{"data":{"user":null}}`,
		"SearchUsers":                 `{"data":{"users":{"total":1,"items":[` + adaUser3921 + `]}}}`,
		"UserOrganizationMemberships": membershipsAnswer3921(acmeBeta3921, `{"id":"usr1","roles":["CONTRIBUTOR"]}`, false),
	}, "ad")
	if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "partially") {
		t.Fatalf("want a usage refusal naming the partial match, got %v", err)
	}
	if _, asked := captured["UserOrganizationMemberships"]; asked || strings.Contains(out, "Acme") {
		t.Errorf("the list must not be read or shown for a partial match (read=%v, out=%q)", asked, out)
	}
}
