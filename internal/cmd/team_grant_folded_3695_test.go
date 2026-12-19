package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmd/team"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3695 (hadron-server#6159 / #6241, cor:agt:080:24, cor:acl:140:02): the
// named App grants WORKERS_STAFF and APP_MEMBERS moved to signed Grants of the
// actions workers.staff and app.members, which a worker or an Agent may hold.
// `team grant add|rm` route those two names through the Grant path;
// TICKER_SUBSCRIBE_WORKERS stays on grantApp / revokeAppGrant.

const worker3695 = "wkr3695"
const agent3695 = "agt3695"

func grant3695(id, action, kind, holder, state string) string {
	revoked := "null"
	if state == "REVOKED" {
		revoked = `"2026-12-18T00:00:00Z"`
	}
	return fmt.Sprintf(`{"id":%q,"appId":"app1","action":%q,"values":{},"holderKind":%q,"holderId":%q,"issuerUserId":null,"requestedByUserId":"u1","requestedByWorkerId":null,"requestedBySessionId":null,"requestedByAgentId":null,"startsAt":null,"expiresAt":null,"maxUses":null,"useCount":0,"reason":"staff","createdAt":"2026-12-18T00:00:00Z","activatedAt":null,"revokedAt":%s,"revokedByUserId":null,"holderDepartedAt":null,"allows":false,"state":%q}`,
		id, action, kind, holder, revoked, state)
}

func responses3695() map[string]string {
	r := taskResponses()
	r["GetWorkerIdInApp"] = `{"data":{"worker":{"id":"` + worker3695 + `"}}}`
	r["TeamGrantHolderAgent"] = `{"data":{"agent":{"id":"` + agent3695 + `"}}}`
	r["TeamCreateGrant"] = `{"data":{"createGrant":` + grant3695("g-new", "workers.staff", "WORKER", worker3695, "PENDING") + `}}`
	r["TeamAppGrantAdd"] = `{"data":{"grantApp":{"id":"ag1","name":"TICKER_SUBSCRIBE_WORKERS","grantedAt":"2026-12-18","revokedAt":null,"app":{"id":"app1"},"worker":{"id":"` + worker3695 + `"}}}}`
	r["TeamRevokeGrant"] = `{"data":{"revokeGrant":` + grant3695("g1", "workers.staff", "WORKER", worker3695, "REVOKED") + `}}`
	r["TeamAppGrantRm"] = `{"data":{"revokeAppGrant":{"id":"ag1","name":"TICKER_SUBSCRIBE_WORKERS","grantedAt":"2026-11-13","revokedAt":"2026-12-18","app":{"id":"app1"},"worker":{"id":"` + worker3695 + `"}}}}`
	for _, n := range []string{"WORKERS_STAFF", "APP_MEMBERS"} {
		r["TeamPreFoldGrantRm"+preFoldOp3695(n)] = `{"data":{"revokeAppGrant":{"id":"ag1","name":"` + n + `","grantedAt":"2026-11-13","revokedAt":"2026-12-18","app":{"id":"app1"},"worker":{"id":"` + worker3695 + `"}}}}`
	}
	return r
}

// preFoldOp3695 names the literal-enum pre-fold revoke operation for a name.
func preFoldOp3695(name string) string {
	if name == "APP_MEMBERS" {
		return "AppMembers"
	}
	return "WorkersStaff"
}

func calls3695(calls *[]attnCall, op string) []attnCall {
	var out []attnCall
	for _, c := range *calls {
		if c.Op == op {
			out = append(out, c)
		}
	}
	return out
}

// Acceptance 1 and 1a: either folded name, to a worker or to an Agent, makes a
// pending Grant of the dotted action through createGrant; grantApp is never
// sent, so no unsigned grant is made (acceptance 4).
func TestGrantAddFoldedNamesCreatePendingGrant3695(t *testing.T) {
	for _, tc := range []struct {
		name, action, holderFlag, kind, holderID string
	}{
		{"WORKERS_STAFF", "workers.staff", "worker", "WORKER", worker3695},
		{"APP_MEMBERS", "app.members", "worker", "WORKER", worker3695},
		{"WORKERS_STAFF", "workers.staff", "agent", "AGENT", agent3695},
		{"APP_MEMBERS", "app.members", "agent", "AGENT", agent3695},
	} {
		t.Run(tc.name+"/"+tc.holderFlag, func(t *testing.T) {
			r := responses3695()
			r["TeamCreateGrant"] = `{"data":{"createGrant":` + grant3695("g-new", tc.action, tc.kind, tc.holderID, "PENDING") + `}}`
			calls, out, err := runTeamTask(t, r, "team", "grant", "add", "holder-ref", tc.name, "--holder", tc.holderFlag, "--reason", "staff the team", "--json")
			if err != nil {
				t.Fatal(err)
			}
			if n := len(calls3695(calls, "TeamAppGrantAdd")); n != 0 {
				t.Fatalf("grantApp sent %d times for %s; the folded names must never reach grantApp", n, tc.name)
			}
			cg := calls3695(calls, "TeamCreateGrant")
			if len(cg) != 1 {
				t.Fatalf("createGrant calls = %d, want 1", len(cg))
			}
			if cg[0].Session != "" {
				t.Fatal("giving a grant is person-only: createGrant carried a worker session")
			}
			in, _ := cg[0].Vars["input"].(map[string]any)
			if in["action"] != tc.action || in["holderKind"] != tc.kind || in["holderRef"] != tc.holderID || in["reason"] != "staff the team" {
				t.Fatalf("createGrant input = %#v", in)
			}
			if v, ok := in["values"].(map[string]any); !ok || len(v) != 0 {
				t.Fatalf("values = %#v, want {} (the action declares no parameter)", in["values"])
			}
			if app, _ := in["appRef"].(string); app == "" {
				t.Fatalf("appRef missing: a person names the App (%#v)", in)
			}
			var dto map[string]any
			if err := json.Unmarshal([]byte(out), &dto); err != nil {
				t.Fatal(err, out)
			}
			if dto["action"] != tc.action || dto["holderKind"] != tc.kind || dto["holderId"] != tc.holderID || dto["state"] != "PENDING" {
				t.Fatalf("--json = %v", dto)
			}
		})
	}
}

// The holder ref resolves to an id: createGrant takes the holder's id, never a URN.
func TestGrantAddFoldedResolvesHolderRef3695(t *testing.T) {
	calls, _, err := runTeamTask(t, responses3695(), "team", "grant", "add", "hrn:agent:acme.com:role", "APP_MEMBERS", "--holder", "agent", "--reason", "r", "--json")
	if err != nil {
		t.Fatal(err)
	}
	a := calls3695(calls, "TeamGrantHolderAgent")
	if len(a) != 1 || a[0].Vars["ref"] != "hrn:agent:acme.com:role" {
		t.Fatalf("agent lookup = %#v", a)
	}
}

// Acceptance 2: TICKER_SUBSCRIBE_WORKERS still goes to grantApp, as today.
func TestGrantAddTickerStaysOnGrantApp3695(t *testing.T) {
	calls, out, err := runTeamTask(t, responses3695(), "team", "grant", "add", "worker-id", "TICKER_SUBSCRIBE_WORKERS", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(calls3695(calls, "TeamCreateGrant")); n != 0 {
		t.Fatalf("createGrant sent for TICKER_SUBSCRIBE_WORKERS")
	}
	ga := calls3695(calls, "TeamAppGrantAdd")
	if len(ga) != 1 || ga[0].Vars["name"] != "TICKER_SUBSCRIBE_WORKERS" || ga[0].Vars["workerRef"] != "worker-id" {
		t.Fatalf("grantApp = %#v", ga)
	}
	var dto map[string]any
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatal(err, out)
	}
	want := []string{"appId", "grantedAt", "id", "name", "revokedAt", "workerId"}
	var got []string
	for k := range dto {
		got = append(got, k)
	}
	sortStrings3695(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AppGrant --json keys = %v, want %v", got, want)
	}
}

func sortStrings3695(s []string) {
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
}

// Refusals before any request: a folded name needs --reason (shown to the
// signer); TICKER_SUBSCRIBE_WORKERS is held by a worker only and takes no reason.
func TestGrantFoldedRefusesBeforeRequests3695(t *testing.T) {
	for _, args := range [][]string{
		{"team", "grant", "add", "w", "WORKERS_STAFF"},
		{"team", "grant", "add", "w", "APP_MEMBERS", "--reason", "  "},
		{"team", "grant", "add", "w", "TICKER_SUBSCRIBE_WORKERS", "--holder", "agent"},
		{"team", "grant", "add", "w", "TICKER_SUBSCRIBE_WORKERS", "--reason", "r"},
		{"team", "grant", "add", "w", "WORKERS_STAFF", "--reason", "r", "--holder", "app"},
		{"team", "grant", "rm", "w", "TICKER_SUBSCRIBE_WORKERS", "--holder", "agent", "--yes"},
		{"team", "grant", "rm", "w", "WORKERS_STAFF", "--holder", "person", "--yes"},
		{"team", "grant", "add", "  ", "WORKERS_STAFF", "--reason", "r"},
		{"team", "grant", "add", "", "APP_MEMBERS", "--reason", "r", "--holder", "agent"},
		{"team", "grant", "rm", " ", "APP_MEMBERS", "--holder", "agent", "--yes"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			calls, _, err := runTeamTask(t, responses3695(), args...)
			if exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("err %v", err)
			}
			if len(*calls) != 0 {
				t.Fatalf("requests sent: %v", *calls)
			}
		})
	}
}

// Acceptance 3: rm of a folded name revokes every live Grant of that action the
// holder has in the App (paging the App's grants to exhaustion), skips ended
// ones and other holders' and other actions', and also revokes a pre-fold
// AppGrant row of the name, which is reported as an AppGrant, never a Grant.
func TestGrantRmFoldedRevokesGrantsAndPreFoldRow3695(t *testing.T) {
	r := responses3695()
	page1 := `{"data":{"appGrants":{"total":5,"items":[` +
		grant3695("g1", "workers.staff", "WORKER", worker3695, "ACTIVE") + `,` +
		grant3695("g2", "workers.staff", "WORKER", worker3695, "REVOKED") + `,` +
		grant3695("g3", "app.members", "WORKER", worker3695, "ACTIVE") + `]}}}`
	page2 := `{"data":{"appGrants":{"total":5,"items":[` +
		grant3695("g4", "workers.staff", "WORKER", "other-worker", "ACTIVE") + `,` +
		grant3695("g5", "workers.staff", "WORKER", worker3695, "PENDING") + `]}}}`
	var mu sync.Mutex
	n := 0
	r["TeamAppGrants"] = page1
	writeTeamBinding(t)
	srv, calls := attnServerHook(t, r, func(op string) {
		if op != "TeamAppGrants" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		n++
		if n == 2 {
			setAttnResponse(r, "TeamAppGrants", page2)
		}
	})
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "team", "grant", "rm", "holder-ref", "WORKERS_STAFF", "--yes", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	pages := calls3695(calls, "TeamAppGrants")
	if len(pages) != 2 || pages[1].Vars["offset"] != float64(3) {
		t.Fatalf("appGrants pages = %#v", pages)
	}
	var revoked []string
	for _, c := range calls3695(calls, "TeamRevokeGrant") {
		revoked = append(revoked, c.Vars["ref"].(string))
	}
	if !reflect.DeepEqual(revoked, []string{"g1", "g5"}) {
		t.Fatalf("revoked %v, want [g1 g5]", revoked)
	}
	legacy := calls3695(calls, "TeamPreFoldGrantRmWorkersStaff")
	if len(legacy) != 1 || legacy[0].Vars["workerRef"] != worker3695 {
		t.Fatalf("pre-fold revoke = %#v", legacy)
	}
	// The name is a literal in the document, so a server whose AppGrantName has
	// dropped it refuses the document statically, naming it; as a variable it
	// would come back as the concealed BAD_USER_INPUT.
	if _, asVar := legacy[0].Vars["name"]; asVar || !strings.Contains(legacy[0].Query, "name: WORKERS_STAFF") {
		t.Fatalf("pre-fold revoke must carry the name as a document literal: vars %v query %q", legacy[0].Vars, legacy[0].Query)
	}
	if n := len(calls3695(calls, "TeamAppGrantRm")); n != 0 {
		t.Fatal("the variable-name revokeAppGrant was sent for a folded name")
	}
	var dto struct {
		Grants   []map[string]any `json:"grants"`
		AppGrant map[string]any   `json:"appGrant"`
	}
	if err := json.Unmarshal([]byte(out.String()), &dto); err != nil {
		t.Fatal(err, out.String())
	}
	if len(dto.Grants) != 2 || dto.AppGrant == nil || dto.AppGrant["name"] != "WORKERS_STAFF" || dto.AppGrant["workerId"] != worker3695 {
		t.Fatalf("--json = %s", out.String())
	}
	if _, isGrant := dto.AppGrant["action"]; isGrant {
		t.Fatal("the pre-fold AppGrant row is shown as a Grant")
	}
}

// An Agent never held an AppGrant, so rm for an Agent holder sends no revokeAppGrant.
func TestGrantRmFoldedAgentSendsNoAppGrantRevoke3695(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g1", "app.members", "AGENT", agent3695, "ACTIVE") + `]}}}`
	calls, out, err := runTeamTask(t, r, "team", "grant", "rm", "role-agent", "APP_MEMBERS", "--holder", "agent", "--yes", "--json")
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"TeamAppGrantRm", "TeamPreFoldGrantRmAppMembers"} {
		if n := len(calls3695(calls, op)); n != 0 {
			t.Fatalf("%s sent for an Agent holder", op)
		}
	}
	if rv := calls3695(calls, "TeamRevokeGrant"); len(rv) != 1 || rv[0].Vars["ref"] != "g1" {
		t.Fatalf("revokeGrant = %#v", rv)
	}
	if !strings.Contains(out, `"appGrant": null`) && !strings.Contains(out, `"appGrant":null`) {
		t.Fatalf("appGrant must be null for an Agent holder: %s", out)
	}
}

// Nothing to revoke at all is a not-found, not a silent success.
func TestGrantRmFoldedNothingHeldIsNotFound3695(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":0,"items":[]}}}`
	r["TeamPreFoldGrantRmAppMembers"] = `{"errors":[{"message":"That worker does not hold this grant.","path":["revokeAppGrant"],"extensions":{"code":"APP_GRANT_NOT_FOUND"}}]}`
	calls, _, err := runTeamTask(t, r, "team", "grant", "rm", "holder-ref", "APP_MEMBERS", "--yes")
	if exitCodeFor(err) != exitcode.NotFound {
		t.Fatalf("err %v", err)
	}
	if n := len(calls3695(calls, "TeamRevokeGrant")); n != 0 {
		t.Fatal("revokeGrant sent with nothing held")
	}
}

// Against a server whose AppGrantName no longer has the folded names, the
// literal in the pre-fold document fails static validation, naming the value:
// there is no such row to revoke, and the Grant revocation still stands.
func TestGrantRmFoldedAfterEnumDropStillRevokesGrants3695(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g1", "workers.staff", "WORKER", worker3695, "ACTIVE") + `]}}}`
	r["TeamPreFoldGrantRmWorkersStaff"] = `{"errors":[{"message":"Value \"WORKERS_STAFF\" does not exist in \"AppGrantName\" enum.","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	_, out, err := runTeamTask(t, r, "team", "grant", "rm", "holder-ref", "WORKERS_STAFF", "--yes", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"g1"`) || !strings.Contains(out, `"appGrant": null`) {
		t.Fatalf("out %s", out)
	}
}

// Only those two answers, and only alone, mean "no pre-fold row" (cli#3741): a
// resolver's BAD_USER_INPUT, a not-found below the field, and a mixed envelope
// are real refusals, and the command fails after naming what it revoked.
func TestGrantRmFoldedPreFoldToleranceIsNarrow3695(t *testing.T) {
	for name, body := range map[string]string{
		"resolver bad input":          `{"errors":[{"message":"Unknown grant name.","path":["revokeAppGrant"],"extensions":{"code":"BAD_USER_INPUT"}}]}`,
		"not found plus forbidden":    `{"errors":[{"message":"none","path":["revokeAppGrant"],"extensions":{"code":"APP_GRANT_NOT_FOUND"}},{"message":"no","path":["revokeAppGrant"],"extensions":{"code":"FORBIDDEN"}}]}`,
		"concealed plus forbidden":    `{"errors":[{"message":"Invalid GraphQL variable input.","extensions":{"code":"BAD_USER_INPUT"}},{"message":"no","extensions":{"code":"FORBIDDEN"}}]}`,
		"not found without path":      `{"errors":[{"message":"none","extensions":{"code":"APP_GRANT_NOT_FOUND"}}]}`,
		"concealed bad input":         `{"errors":[{"message":"Invalid GraphQL variable input.","extensions":{"code":"BAD_USER_INPUT"}}]}`,
		"validation of another value": `{"errors":[{"message":"Value \"APP_MEMBERS\" does not exist in \"AppGrantName\" enum.","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"validation plus forbidden":   `{"errors":[{"message":"Value \"WORKERS_STAFF\" does not exist in \"AppGrantName\" enum.","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"no","extensions":{"code":"FORBIDDEN"}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := responses3695()
			r["TeamAppGrants"] = `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g1", "workers.staff", "WORKER", worker3695, "ACTIVE") + `]}}}`
			r["TeamPreFoldGrantRmWorkersStaff"] = body
			run := runTeamTaskFactory(t, r, "team", "grant", "rm", "holder-ref", "WORKERS_STAFF", "--yes", "--json")
			if run.Err == nil {
				t.Fatal("a real refusal of the pre-fold step was swallowed")
			}
			if errOut := run.Factory.IOStreams.ErrOut.(*strings.Builder).String(); !strings.Contains(errOut, "revoked before the failure: g1") {
				t.Fatalf("stderr does not name the grant already revoked: %q", errOut)
			}
		})
	}
}

// Any other failure of the pre-fold step is the command's failure.
func TestGrantRmFoldedPreFoldOtherErrorFails3695(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":0,"items":[]}}}`
	r["TeamPreFoldGrantRmWorkersStaff"] = `{"errors":[{"message":"no","extensions":{"code":"FORBIDDEN"}}]}`
	_, _, err := runTeamTask(t, r, "team", "grant", "rm", "holder-ref", "WORKERS_STAFF", "--yes")
	if exitCodeFor(err) != exitcode.Forbidden {
		t.Fatalf("err %v", err)
	}
}

// rm of TICKER_SUBSCRIBE_WORKERS is unchanged: revokeAppGrant only.
func TestGrantRmTickerStaysOnRevokeAppGrant3695(t *testing.T) {
	calls, _, err := runTeamTask(t, responses3695(), "team", "grant", "rm", "worker-id", "TICKER_SUBSCRIBE_WORKERS", "--yes", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(calls3695(calls, "TeamAppGrants")) + len(calls3695(calls, "TeamRevokeGrant")) + len(calls3695(calls, "TeamPreFoldGrantRmWorkersStaff")) + len(calls3695(calls, "TeamPreFoldGrantRmAppMembers")); n != 0 {
		t.Fatal("Grant path used for TICKER_SUBSCRIBE_WORKERS")
	}
	if rm := calls3695(calls, "TeamAppGrantRm"); len(rm) != 1 || rm[0].Vars["workerRef"] != "worker-id" {
		t.Fatalf("revokeAppGrant = %#v", rm)
	}
}

// The instructed rm of a folded name: the App's grants are read as the person
// (no worker session: a worker session reads an empty page), and each revoke,
// of the Grant and of the pre-fold row, carries the claim and the session.
func TestGrantRmFoldedInstructed3695(t *testing.T) {
	teamGitDir(t)
	srv, calls := snapshotServer1614(t, func(c snapshotCall1614) string {
		switch c.OperationName {
		case "GetBoundSessionEnd":
			return `{"data":{"session":{"id":"s-new","endedAt":null,"endReason":null}}}`
		case "TeamAppIdentity":
			return teamAppIdentityJSON
		case "GetWorkerIdInApp":
			return `{"data":{"worker":{"id":"` + worker3695 + `"}}}`
		case "TeamAppGrants":
			return `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g1", "workers.staff", "WORKER", worker3695, "ACTIVE") + `]}}}`
		case "TeamRevokeGrantInstructed":
			return `{"data":{"revokeGrant":` + grant3695("g1", "workers.staff", "WORKER", worker3695, "REVOKED") + `}}`
		case "TeamPreFoldGrantRmWorkersStaffInstructed":
			return `{"errors":[{"message":"none","path":["revokeAppGrant"],"extensions":{"code":"APP_GRANT_NOT_FOUND"}}]}`
		}
		t.Errorf("unexpected operation %s", c.OperationName)
		return `{}`
	})
	writeTeamBindingIn(t, os.Getenv(team.GitDirEnv), srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "grant", "rm", "holder-ref", "WORKERS_STAFF", "--yes", "--instruction", "task:one", "--app", app1594, "--json", "--server", srv.URL})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	seen := map[string]snapshotCall1614{}
	for _, c := range *calls {
		seen[c.OperationName] = c
	}
	if c, ok := seen["TeamAppGrants"]; !ok || c.Session != "" {
		t.Fatalf("appGrants read must go as the person: %#v", c)
	}
	for _, op := range []string{"TeamRevokeGrantInstructed", "TeamPreFoldGrantRmWorkersStaffInstructed"} {
		c, ok := seen[op]
		if !ok || c.Session == "" || c.Variables["instruction"] == nil {
			t.Fatalf("%s must carry the claim and the session: %#v", op, c)
		}
	}
	if _, plain := seen["TeamRevokeGrant"]; plain {
		t.Fatal("plain revokeGrant sent on the instructed path")
	}
	if !strings.Contains(out.String(), `"g1"`) {
		t.Fatalf("out %s", out.String())
	}
}

// LOCAL F1 / BLIND F1: an EXPIRED or SPENT grant allows nothing, and the
// server's endGrant leaves it as it is (no stamp, changed:false), so rm never
// sends revokeGrant for one and never lists it as revoked.
func TestGrantRmFoldedSkipsExpiredAndSpent3695(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":3,"items":[` +
		grant3695("g1", "app.members", "AGENT", agent3695, "EXPIRED") + `,` +
		grant3695("g2", "app.members", "AGENT", agent3695, "SPENT") + `,` +
		grant3695("g3", "app.members", "AGENT", agent3695, "ACTIVE") + `]}}}`
	r["TeamRevokeGrant"] = `{"data":{"revokeGrant":` + grant3695("g3", "app.members", "AGENT", agent3695, "REVOKED") + `}}`
	calls, out, err := runTeamTask(t, r, "team", "grant", "rm", "role-agent", "APP_MEMBERS", "--holder", "agent", "--yes", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if rv := calls3695(calls, "TeamRevokeGrant"); len(rv) != 1 || rv[0].Vars["ref"] != "g3" {
		t.Fatalf("revokeGrant = %#v, want only g3", rv)
	}
	if strings.Contains(out, `"g1"`) || strings.Contains(out, `"g2"`) || !strings.Contains(out, `"g3"`) {
		t.Fatalf("--json = %s", out)
	}
}

// A holder whose only grants of the action are EXPIRED or SPENT has nothing to
// revoke: exit 4, and no revokeGrant is sent.
func TestGrantRmFoldedExpiredOnlyIsNotFound3695(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":2,"items":[` +
		grant3695("g1", "app.members", "AGENT", agent3695, "EXPIRED") + `,` +
		grant3695("g2", "app.members", "AGENT", agent3695, "SPENT") + `]}}}`
	calls, _, err := runTeamTask(t, r, "team", "grant", "rm", "role-agent", "APP_MEMBERS", "--holder", "agent", "--yes", "--json")
	if exitCodeFor(err) != exitcode.NotFound {
		t.Fatalf("err %v, want exit 4", err)
	}
	if n := len(calls3695(calls, "TeamRevokeGrant")); n != 0 {
		t.Fatalf("revokeGrant sent %d times for ended grants", n)
	}
}

// A grant that ends between the read and the revoke comes back as it is; it
// is not reported as revoked, so with nothing else revoked rm exits 4.
func TestGrantRmFoldedGrantEndedMeanwhileIsNotCounted3695(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g1", "app.members", "AGENT", agent3695, "ACTIVE") + `]}}}`
	r["TeamRevokeGrant"] = `{"data":{"revokeGrant":` + grant3695("g1", "app.members", "AGENT", agent3695, "EXPIRED") + `}}`
	calls, _, err := runTeamTask(t, r, "team", "grant", "rm", "role-agent", "APP_MEMBERS", "--holder", "agent", "--yes", "--json")
	if exitCodeFor(err) != exitcode.NotFound {
		t.Fatalf("err %v, want exit 4", err)
	}
	if n := len(calls3695(calls, "TeamRevokeGrant")); n != 1 {
		t.Fatalf("revokeGrant sent %d times, want 1", n)
	}
}
