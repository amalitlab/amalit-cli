package cmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4516: `amalit access audit [--user <user>] <resource>...` wraps the effectiveAccesses list query.
// Build rules (Xenophon's CHECKED T1 from Vera's FIT, cor:acl:060:01): not admin-only, --user defaults to the
// caller; an absent resource and one the caller cannot open are the same null and print identically (QAEB = A);
// --json entries are positional and null stays null; FORBIDDEN fails the whole call; more than 200 resources is
// refused (BAD_USER_INPUT on the server), never answered with a shorter list.

const audit4516Me = `{"data":{"me":{"id":"u-me","name":"Me","email":"me@acme.com","handle":"me","githubUsername":null,"roles":[]}}}`

func audit4516Entry(urn, kind, role string, read bool, sources ...string) string {
	grants := []string{}
	for _, s := range sources {
		grants = append(grants, `{"source":"`+s+`","role":"`+role+`","via":null}`)
	}
	roleJSON := "null"
	if role != "" {
		roleJSON = `"` + role + `"`
	}
	return fmt.Sprintf(`{"user":{"id":"u-me","name":"Me","email":"me@acme.com","handle":"me"},"resourceUrn":%q,"resourceKind":%q,`+
		`"canRead":%t,"canWrite":false,"canManage":false,"canDelete":false,"role":%s,"grants":[%s]}`,
		urn, kind, read, roleJSON, strings.Join(grants, ","))
}

func audit4516Run(t *testing.T, responses map[string]string, args ...string) (string, map[string]json.RawMessage, error) {
	t.Helper()
	gql, captured := captureGraphQL(t, responses)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"access", "audit"}, args...), "--server", gql.URL))
	err := root.Execute()
	return out.String(), captured, err
}

// The subject defaults to the caller: no --user means the `me` id, for any signed-in user (self-audit).
func TestAccessAuditDefaultsToTheCaller4516(t *testing.T) {
	_, captured, err := audit4516Run(t, map[string]string{
		"Me":                audit4516Me,
		"EffectiveAccesses": `{"data":{"effectiveAccesses":[` + audit4516Entry("hrn:mem:acme.com:kb", "memory", "reader", true, "MEMORY_MEMBER") + `]}}`,
	}, "hrn:mem:acme.com:kb", "--json")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var vars struct {
		User      string   `json:"user"`
		Resources []string `json:"resources"`
	}
	if err := json.Unmarshal(captured["EffectiveAccesses"], &vars); err != nil {
		t.Fatalf("variables: %v (%s)", err, captured["EffectiveAccesses"])
	}
	if vars.User != "u-me" {
		t.Errorf("user = %q, want the caller's id u-me", vars.User)
	}
	if len(vars.Resources) != 1 || vars.Resources[0] != "hrn:mem:acme.com:kb" {
		t.Errorf("resources = %q", vars.Resources)
	}
}

// --user names another subject, resolved like `access check`'s <user>.
func TestAccessAuditUserFlagResolvesTheSubject4516(t *testing.T) {
	_, captured, err := audit4516Run(t, map[string]string{
		"SearchUsers":       `{"data":{"users":{"total":1,"items":[` + searchUserJSON("u-alice", "Alice", "alice@acme.com", "alice") + `]}}}`,
		"EffectiveAccesses": `{"data":{"effectiveAccesses":[null]}}`,
	}, "--user", "alice@acme.com", "hrn:mem:acme.com:kb", "--json")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(string(captured["EffectiveAccesses"]), `"user":"u-alice"`) {
		t.Errorf("variables = %s, want user u-alice", captured["EffectiveAccesses"])
	}
	if _, asked := captured["Me"]; asked {
		t.Error("--user given, but the caller was looked up too")
	}
}

// --json: the asked resources in order, and one entry per resource at the same place; null stays null,
// a repeated resource is answered at each place, and a no-access answer is an entry, not a null.
func TestAccessAuditJSONIsPositionalAndNullStaysNull4516(t *testing.T) {
	out, captured, err := audit4516Run(t, map[string]string{
		"Me": audit4516Me,
		"EffectiveAccesses": `{"data":{"effectiveAccesses":[` +
			audit4516Entry("hrn:mem:acme.com:kb", "memory", "reader", true, "MEMORY_MEMBER") + `,null,` +
			audit4516Entry("hrn:app:acme.com:support", "app", "", false) + `,` +
			audit4516Entry("hrn:mem:acme.com:kb", "memory", "reader", true, "MEMORY_MEMBER") + `]}}`,
	}, "hrn:mem:acme.com:kb", "hrn:mem:acme.com:gone", "hrn:app:acme.com:support", "hrn:mem:acme.com:kb", "--json")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var got struct {
		User      map[string]any    `json:"user"`
		Resources []string          `json:"resources"`
		Accesses  []json.RawMessage `json:"accesses"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("--json did not parse: %v\n%s", err, out)
	}
	want := []string{"hrn:mem:acme.com:kb", "hrn:mem:acme.com:gone", "hrn:app:acme.com:support", "hrn:mem:acme.com:kb"}
	if fmt.Sprint(got.Resources) != fmt.Sprint(want) {
		t.Errorf("resources = %q, want %q", got.Resources, want)
	}
	if !strings.Contains(string(captured["EffectiveAccesses"]), `"resources":["hrn:mem:acme.com:kb","hrn:mem:acme.com:gone","hrn:app:acme.com:support","hrn:mem:acme.com:kb"]`) {
		t.Errorf("the resources were not sent in the order asked: %s", captured["EffectiveAccesses"])
	}
	if len(got.Accesses) != 4 {
		t.Fatalf("accesses has %d entries, want 4 (one per resource asked): %s", len(got.Accesses), out)
	}
	if string(got.Accesses[1]) != "null" {
		t.Errorf("accesses[1] = %s, want null", got.Accesses[1])
	}
	for _, i := range []int{0, 2, 3} {
		if string(got.Accesses[i]) == "null" {
			t.Errorf("accesses[%d] is null, want an entry", i)
		}
	}
	var noAccess struct {
		CanRead bool              `json:"canRead"`
		Role    *string           `json:"role"`
		Grants  []json.RawMessage `json:"grants"`
	}
	if err := json.Unmarshal(got.Accesses[2], &noAccess); err != nil || noAccess.Grants == nil || len(noAccess.Grants) != 0 || noAccess.Role != nil {
		t.Errorf("a no-access entry must carry grants [] and role null: %s (%v)", got.Accesses[2], err)
	}
	if got.User["id"] != "u-me" {
		t.Errorf("user = %v, want the caller", got.User)
	}
}

// QAEB = A: the human output prints every null identically, and never words it as "not found" or "no access",
// which would tell an absent resource from one the caller cannot open.
func TestAccessAuditPrintsAbsentAndUnopenableIdentically4516(t *testing.T) {
	out, _, err := audit4516Run(t, map[string]string{
		"Me": audit4516Me,
		"EffectiveAccesses": `{"data":{"effectiveAccesses":[null,` +
			audit4516Entry("hrn:mem:acme.com:kb", "memory", "", false) + `,null]}}`,
	}, "hrn:mem:acme.com:absent", "hrn:mem:acme.com:kb", "hrn:mem:acme.com:hidden")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var absent, hidden, noAccess string
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.Contains(line, "hrn:mem:acme.com:absent"):
			absent = line
		case strings.Contains(line, "hrn:mem:acme.com:hidden"):
			hidden = line
		case strings.Contains(line, "hrn:mem:acme.com:kb"):
			noAccess = line
		}
	}
	if absent == "" || hidden == "" || noAccess == "" {
		t.Fatalf("a resource is missing from the output:\n%s", out)
	}
	if a, h := strings.Replace(absent, "absent", "X", 1), strings.Replace(hidden, "hidden", "X", 1); strings.TrimRight(a, " ") != strings.TrimRight(h, " ") {
		t.Errorf("the two null rows differ beyond the resource name:\n%q\n%q", absent, hidden)
	}
	for _, line := range []string{absent, hidden} {
		low := strings.ToLower(line)
		if strings.Contains(low, "not found") || strings.Contains(low, "no access") || strings.Contains(low, "forbidden") || strings.Contains(low, "does not exist") {
			t.Errorf("a null row names a cause: %q", line)
		}
	}
	if absent == noAccess || strings.Replace(noAccess, "kb", "X", 1) == strings.Replace(absent, "absent", "X", 1) {
		t.Errorf("a no-access answer printed like a null: %q", noAccess)
	}
}

// A refusal about the caller fails the whole call: exit 8 and no partial table or JSON.
func TestAccessAuditForbiddenFailsTheWholeCall4516(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		args := []string{"--user", "alice@acme.com", "hrn:mem:acme.com:kb", "hrn:mem:acme.com:other"}
		if asJSON {
			args = append(args, "--json")
		}
		out, _, err := audit4516Run(t, map[string]string{
			"SearchUsers":       `{"data":{"users":{"total":1,"items":[` + searchUserJSON("u-alice", "Alice", "alice@acme.com", "alice") + `]}}}`,
			"EffectiveAccesses": `{"data":null,"errors":[{"message":"Forbidden","extensions":{"code":"FORBIDDEN"}}]}`,
		}, args...)
		if code := exitCodeFor(err); code != exitcode.Forbidden {
			t.Errorf("json=%t: exit %d (%v), want %d", asJSON, code, err, exitcode.Forbidden)
		}
		if strings.Contains(out, "hrn:mem:acme.com") || strings.Contains(out, "accesses") {
			t.Errorf("json=%t: a refused audit printed results: %q", asJSON, out)
		}
	}
}

// An unknown subject fails the whole call as not found (exit 4).
func TestAccessAuditUnknownSubjectIsNotFound4516(t *testing.T) {
	// The ref misses both user lookups, so it passes through as a literal id and the server's answer decides.
	_, _, err := audit4516Run(t, map[string]string{
		"GetUser":           `{"data":{"user":null}}`,
		"SearchUsers":       `{"data":{"users":{"total":0,"items":[]}}}`,
		"EffectiveAccesses": `{"data":null,"errors":[{"message":"Not found","extensions":{"code":"NOT_FOUND","subject":"user"}}]}`,
	}, "--user", "u-ghost", "hrn:mem:acme.com:kb")
	if code := exitCodeFor(err); code != exitcode.NotFound {
		t.Errorf("exit %d (%v), want %d", exitCodeFor(err), err, exitcode.NotFound)
	}
}

// More than 200 resources is refused before any request (the server would answer BAD_USER_INPUT, never a shorter
// list); exactly 200 is asked in one call. The CLI does not batch, so it never says it did.
func TestAccessAuditRefusesMoreThan200Resources4516(t *testing.T) {
	refs := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("hrn:mem:acme.com:m%d", i)
		}
		return out
	}
	_, captured, err := audit4516Run(t, map[string]string{"Me": audit4516Me}, refs(201)...)
	if code := exitCodeFor(err); code != exitcode.Usage {
		t.Errorf("201 resources: exit %d (%v), want %d", code, err, exitcode.Usage)
	}
	if err != nil && !strings.Contains(err.Error(), "200") {
		t.Errorf("the refusal does not name the limit: %v", err)
	}
	if len(captured) != 0 {
		t.Errorf("201 resources reached the server: %v", captured)
	}

	nulls := strings.TrimSuffix(strings.Repeat("null,", 200), ",")
	_, captured, err = audit4516Run(t, map[string]string{
		"Me":                audit4516Me,
		"EffectiveAccesses": `{"data":{"effectiveAccesses":[` + nulls + `]}}`,
	}, append(refs(200), "--json")...)
	if err != nil {
		t.Fatalf("200 resources: %v", err)
	}
	if _, ok := captured["EffectiveAccesses"]; !ok {
		t.Error("200 resources were not asked")
	}
}

// Bad input is a usage error before any request: no resource, or a shorthand that is not a full URN.
func TestAccessAuditRejectsBadInputLocally4516(t *testing.T) {
	for name, args := range map[string][]string{
		"no resource": {},
		"shorthand":   {"hrn:mem:acme.com:kb", "acme.com::kb"},
	} {
		_, captured, err := audit4516Run(t, map[string]string{"Me": audit4516Me}, args...)
		if code := exitCodeFor(err); code != exitcode.Usage {
			t.Errorf("%s: exit %d (%v), want %d", name, code, err, exitcode.Usage)
		}
		if _, asked := captured["EffectiveAccesses"]; asked {
			t.Errorf("%s: the query was sent", name)
		}
	}
}

// A server answer that is not one entry per resource is an error, never a list printed against the wrong names.
func TestAccessAuditRefusesAMisalignedAnswer4516(t *testing.T) {
	out, _, err := audit4516Run(t, map[string]string{
		"Me":                audit4516Me,
		"EffectiveAccesses": `{"data":{"effectiveAccesses":[null]}}`,
	}, "hrn:mem:acme.com:a", "hrn:mem:acme.com:b", "--json")
	if err == nil {
		t.Fatalf("a 1-entry answer to 2 resources was accepted: %s", out)
	}
	if strings.Contains(out, "accesses") {
		t.Errorf("a misaligned answer printed results: %s", out)
	}
}

// An explicitly empty --user (say --user "$VAR" with VAR unset) is a usage error, never the caller: the person meant
// someone else, and auditing themselves instead would answer a question nobody asked (review:an-empty-flag-is-not-
// an-absent-flag).
func TestAccessAuditEmptyUserIsAUsageError4516(t *testing.T) {
	for _, v := range []string{"--user=", "--user=  "} {
		_, captured, err := audit4516Run(t, map[string]string{"Me": audit4516Me}, v, "hrn:mem:acme.com:kb")
		if code := exitCodeFor(err); code != exitcode.Usage {
			t.Errorf("%q: exit %d (%v), want %d", v, code, err, exitcode.Usage)
		}
		if len(captured) != 0 {
			t.Errorf("%q: a request was sent: %v", v, captured)
		}
	}
}

// One glyph, one meaning (review:a-new-meaning-for-an-existing-glyph): "—" marks only an unavailable row's unknown
// cells. An answered row with no role says "none", a definite answer, so it never reads like an unavailable one.
func TestAccessAuditDashMeansOnlyUnavailable4516(t *testing.T) {
	out, _, err := audit4516Run(t, map[string]string{
		"Me":                audit4516Me,
		"EffectiveAccesses": `{"data":{"effectiveAccesses":[` + audit4516Entry("hrn:mem:acme.com:kb", "memory", "", false) + `,null]}}`,
	}, "hrn:mem:acme.com:kb", "hrn:mem:acme.com:gone")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "hrn:mem:acme.com:kb") && strings.Contains(line, "—") {
			t.Errorf("an answered row uses the unavailable glyph: %q", line)
		}
		if strings.Contains(line, "hrn:mem:acme.com:gone") && !strings.Contains(line, "—") {
			t.Errorf("the unavailable row lost its glyph: %q", line)
		}
	}
}
