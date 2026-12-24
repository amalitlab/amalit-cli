package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4420 (QZF, answered a): the server dropped WORKERS_STAFF and APP_MEMBERS from
// AppGrantName (hadron-server#6242), so `team grant rm` of either name no longer tries
// a pre-fold App grant row. It revokes the signed Grants and nothing else; the --json
// `appGrant` key stays, always null, so a script reading it keeps working.

// revokeAppGrantCalls4420 lists every request whose document is a revokeAppGrant call.
func revokeAppGrantCalls4420(calls *[]attnCall) []attnCall {
	var out []attnCall
	for _, c := range *calls {
		if strings.Contains(c.Query, "revokeAppGrant") {
			out = append(out, c)
		}
	}
	return out
}

func TestGrantRmFoldedNamesSendNoRevokeAppGrant4420(t *testing.T) {
	for _, name := range []string{"WORKERS_STAFF", "APP_MEMBERS"} {
		for _, extra := range [][]string{nil, {"--holder", "agent"}} {
			r := responses3695()
			action := map[string]string{"WORKERS_STAFF": "workers.staff", "APP_MEMBERS": "app.members"}[name]
			holderKind, holderID := "WORKER", worker3695
			if extra != nil {
				holderKind, holderID = "AGENT", agent3695
			}
			r["TeamAppGrants"] = `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g1", action, holderKind, holderID, "ACTIVE") + `]}}}`
			argv := append([]string{"team", "grant", "rm", "holder-ref", name, "--yes", "--json"}, extra...)
			calls, out, err := runTeamTask(t, r, argv...)
			if err != nil {
				t.Fatalf("%s %v: %v", name, extra, err)
			}
			if rv := revokeAppGrantCalls4420(calls); len(rv) != 0 {
				t.Errorf("%s %v: revokeAppGrant was sent: %#v", name, extra, rv)
			}
			// The signed Grant is still revoked (positive pin).
			if rv := calls3695(calls, "TeamRevokeGrant"); len(rv) != 1 || rv[0].Vars["ref"] != "g1" {
				t.Errorf("%s %v: revokeGrant = %#v", name, extra, rv)
			}
			if !strings.Contains(out, `"appGrant": null`) && !strings.Contains(out, `"appGrant":null`) {
				t.Errorf("%s %v: the appGrant key must stay, null: %s", name, extra, out)
			}
		}
	}
}

func TestGrantRmFoldedNothingHeldIsNotFoundWithoutRevokeAppGrant4420(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":0,"items":[]}}}`
	calls, _, err := runTeamTask(t, r, "team", "grant", "rm", "holder-ref", "APP_MEMBERS", "--yes")
	if exitCodeFor(err) != exitcode.NotFound {
		t.Fatalf("err %v", err)
	}
	if rv := revokeAppGrantCalls4420(calls); len(rv) != 0 {
		t.Fatalf("revokeAppGrant was sent: %#v", rv)
	}
}

// The four pre-fold documents are gone: no query names a removed enum value as a literal.
func TestNoDocumentNamesARemovedAppGrantName4420(t *testing.T) {
	b, err := os.ReadFile("../api/queries/teamcontrols.graphql")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"name: WORKERS_STAFF", "name: APP_MEMBERS", "TeamPreFoldGrantRm"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("teamcontrols.graphql still holds %q", bad)
		}
	}
}
