package cmd

import (
	"strings"
	"testing"
)

// amalit-cli#4461 over amalit-server#8430: a repeat of a pending ask returns the FIRST grant and its
// terms. Text mode says so when the returned terms differ from what this call sent, judged by the
// terms and never by createdAt against the client's clock (the gate's binding condition on #4461):
// the client's clock can run ahead of the database's.

func returnedGrant4461(startsAt, expiresAt, maxUses, reason, createdAt string) string {
	q := func(s string) string {
		if s == "" {
			return "null"
		}
		return `"` + s + `"`
	}
	mu := "null"
	if maxUses != "" {
		mu = maxUses
	}
	return `{"data":{"createGrant":{"id":"g1","action":"node.read","values":{"node":["n1"]},"holderKind":"WORKER","holderId":"wkr1","startsAt":` + q(startsAt) +
		`,"expiresAt":` + q(expiresAt) + `,"maxUses":` + mu + `,"useCount":0,"reason":` + q(reason) + `,"createdAt":` + q(createdAt) +
		`,"activatedAt":null,"revokedAt":null,"allows":false,"state":"PENDING","requestedByAgentId":null}}}`
}

func requestArgs4461(extra ...string) []string {
	return append([]string{"team", "grant", "request", "--action", "node.read", "--values", `{"node":["n1"]}`, "--reason", "need it"}, extra...)
}

func runRequest4461(t *testing.T, resp string, argv ...string) (stdout, stderr string) {
	t.Helper()
	_, out, errOut, err := runTeamTaskAll1524(t, map[string]string{"TeamCreateGrant": resp}, argv...)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	return out, errOut
}

const existingNote4461 = "already exists"

// A repeat with a changed expiry, count or reason says the existing grant's terms stand and names what was not applied.
func TestGrantRequestSaysAnExistingGrantsTermsStand4461(t *testing.T) {
	cases := map[string]struct {
		resp string
		args []string
		want string
	}{
		"expiry":  {returnedGrant4461("", "2026-12-25T00:00:00Z", "", "need it", "2026-12-24T10:00:00Z"), requestArgs4461("--expires-at", "2026-12-31T00:00:00Z"), "expiry"},
		"count":   {returnedGrant4461("", "", "3", "need it", "2026-12-24T10:00:00Z"), requestArgs4461("--max-uses", "5"), "count"},
		"starts":  {returnedGrant4461("2026-12-24T00:00:00Z", "", "", "need it", "2026-12-24T10:00:00Z"), requestArgs4461("--starts-at", "2026-12-26T00:00:00Z"), "start"},
		"reason":  {returnedGrant4461("", "", "", "first reason", "2026-12-24T10:00:00Z"), requestArgs4461(), "reason"},
		"no max":  {returnedGrant4461("", "", "", "need it", "2026-12-24T10:00:00Z"), requestArgs4461("--max-uses", "2"), "count"},
		"max set": {returnedGrant4461("", "", "9", "need it", "2026-12-24T10:00:00Z"), requestArgs4461("--max-uses", "2"), "count"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			out, errOut := runRequest4461(t, c.resp, c.args...)
			if !strings.Contains(errOut, existingNote4461) || !strings.Contains(errOut, "its terms stand") || !strings.Contains(errOut, c.want) {
				t.Errorf("%s: want the existing-grant notice naming %q, got stderr %q", name, c.want, errOut)
			}
			if !strings.Contains(errOut, "2026-12-24T10:00:00Z") {
				t.Errorf("%s: the notice must say when the grant was created: %q", name, errOut)
			}
			if strings.Contains(errOut, "identical") {
				t.Errorf("%s: the terms differ, so it must not say identical: %q", name, errOut)
			}
			if !strings.Contains(errOut, "Only its requester may withdraw it, and whoever manages the App may revoke it") {
				t.Errorf("%s: the notice must say who may change the grant: %q", name, errOut)
			}
			if strings.Contains(out, existingNote4461) {
				t.Errorf("%s: the notice belongs on stderr, not stdout", name)
			}
			if !strings.Contains(errOut, "request-signature g1") {
				t.Errorf("%s: the next-step line must stay: %q", name, errOut)
			}
		})
	}
}

// The binding condition: a grant created by THIS call, however far ahead the client clock runs (its createdAt is long
// before "now"), shows no notice when its terms are the ones sent. Dates are compared as instants, not strings.
func TestGrantRequestSaysNothingWhenTheTermsAreTheOnesSent4461(t *testing.T) {
	cases := map[string]struct {
		resp string
		args []string
	}{
		"client clock ahead (createdAt long before now)":   {returnedGrant4461("", "2026-12-31T00:00:00Z", "5", "need it", "2000-01-01T00:00:00Z"), requestArgs4461("--expires-at", "2026-12-31T00:00:00Z", "--max-uses", "5")},
		"same instant, another offset":                     {returnedGrant4461("", "2026-12-31T01:00:00+01:00", "", "need it", "2026-12-24T10:00:00Z"), requestArgs4461("--expires-at", "2026-12-31T00:00:00Z")},
		"omitted terms are not compared (server defaults)": {returnedGrant4461("2026-12-24T00:00:00Z", "2027-01-24T00:00:00Z", "7", "need it", "2026-12-24T10:00:00Z"), requestArgs4461()},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, errOut := runRequest4461(t, c.resp, c.args...)
			if strings.Contains(errOut, existingNote4461) || strings.Contains(errOut, "terms stand") {
				t.Errorf("nothing was dropped, so no notice: %q", errOut)
			}
			if !strings.Contains(errOut, "pending until a person signs it") {
				t.Errorf("the ordinary line must stay: %q", errOut)
			}
		})
	}
}

// --json is unchanged: no notice anywhere, and the DTO is the returned grant.
func TestGrantRequestJSONCarriesNoNotice4461(t *testing.T) {
	out, errOut := runRequest4461(t, returnedGrant4461("", "2026-12-25T00:00:00Z", "", "first reason", "2026-12-24T10:00:00Z"), requestArgs4461("--expires-at", "2026-12-31T00:00:00Z", "--json")...)
	if strings.Contains(out, existingNote4461) || strings.Contains(errOut, existingNote4461) {
		t.Errorf("--json must stay unchanged: %q / %q", out, errOut)
	}
	if !strings.Contains(out, `"reason": "first reason"`) && !strings.Contains(out, `"reason":"first reason"`) {
		t.Errorf("the DTO is the returned grant: %s", out)
	}
}
