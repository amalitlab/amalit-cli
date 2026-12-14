package cmd

import (
	"fmt"
	"testing"
)

// whoami3791 builds an AuthContext reply for a signed-in user. handle and
// roles are raw JSON so a case can send null or an empty list.
func whoami3791(handle, roles, impersonation string) string {
	return fmt.Sprintf(`{"data":{"authContext":{"principalType":"USER","appId":null,"agentId":null,
		"user":{"id":"u-1","name":"Ada Example","email":"ada@e2e.test","handle":%s,"githubUsername":null,"roles":%s},
		"apiKey":null,"impersonation":%s}}}`, handle, roles, impersonation)
}

func runWhoami3791(t *testing.T, reply string, args ...string) string {
	t.Helper()
	srv := fakeGraphQL(t, map[string]string{"AuthContext": reply})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"auth", "whoami", "--server", srv.URL}, args...))
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// #3791: the help promises name, email, handle and platform roles. The first
// line stays as it was; the handle and the roles follow it.
func TestAuthWhoamiTextShowsHandleAndRoles3791(t *testing.T) {
	for _, tc := range []struct {
		name, handle, roles, impersonation, want string
	}{
		{"handle and one role", `"ada"`, `["READER"]`, `null`,
			"Ada Example (ada@e2e.test)\nhandle: @ada\nroles: READER\n"},
		{"several roles", `"ada"`, `["ADMIN","READER"]`, `null`,
			"Ada Example (ada@e2e.test)\nhandle: @ada\nroles: ADMIN, READER\n"},
		{"neither is said, not left out", `null`, `[]`, `null`,
			"Ada Example (ada@e2e.test)\nhandle: none\nroles: none\n"},
		{"impersonation stays on the first line", `"ada"`, `["READER"]`,
			`{"sessionId":"s","organizationId":"org-1","expiresAt":"2100-01-01T00:00:00Z","readOnly":true,"actorUser":{"id":"a","handle":"ops","name":"Ops"}}`,
			"Ada Example (ada@e2e.test) — IMPERSONATED (read-only), org org-1, as Ops, expires 2100-01-01T00:00:00Z\nhandle: @ada\nroles: READER\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := runWhoami3791(t, whoami3791(tc.handle, tc.roles, tc.impersonation)); got != tc.want {
				t.Errorf("text = %q, want %q", got, tc.want)
			}
		})
	}
}

// #3791: only the text output moves.
func TestAuthWhoamiJSONUnchanged3791(t *testing.T) {
	got := runWhoami3791(t, whoami3791(`"ada"`, `["READER"]`, `null`), "--json")
	want := `{
  "id": "u-1",
  "name": "Ada Example",
  "email": "ada@e2e.test",
  "handle": "ada",
  "roles": [
    "READER"
  ],
  "principalType": "USER"
}
`
	if got != want {
		t.Errorf("--json = %q, want %q", got, want)
	}
}
