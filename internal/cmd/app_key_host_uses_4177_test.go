package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// hadron-cli#4177 (hadron-server#6234 and #7468, cor:agt:070:07): `app key list --scopes --host-uses` shows every
// action and every operation id of a use. One GraphQL request with several root fields is ONE use, so a use lists
// the actions and operation ids of all its fields; action and operationId stay the first of them.

const keysUses4177 = `{"data":{"appKeysPage":{"items":[
 {"id":"key_1","keyPreview":"hdr_app_AAAA…1111","label":"ops","createdAt":"2026-12-01T00:00:00Z","lastUsedAt":null,"revokedAt":null,
  "scopes":[{"scope":"host:operate","hostId":"orca1","grantedAt":"2026-12-01T00:00:00Z","grantedBy":"u1"}],
  "hostUsesPage":{"items":[
   {"hostId":"orca1","action":"read","actions":["read","collect","task_write"],"count":7,"operationId":"op_a","operationIds":["op_a","op_b"],"refusedCode":"APP_KEY_SCOPE_REQUIRED","usedAt":"2026-12-20T00:00:00Z"},
   {"hostId":"orca1","action":"register","actions":["register"],"count":1,"operationId":null,"operationIds":[],"refusedCode":null,"usedAt":"2026-12-19T00:00:00Z"},
   {"hostId":"orca1","action":"call","actions":["call"],"count":null,"operationId":"op_c","operationIds":["op_c"],"refusedCode":null,"usedAt":"2026-12-18T00:00:00Z"}],
   "total":3,"hasMore":false}}],
 "total":1,"hasMore":false,"nextCursor":null}}}`

func TestAppKeyHostUsesSelectsTheListsOfAUse4177(t *testing.T) {
	for name, q := range map[string]string{"plain": gen.AppKeysScopesHostUses_Operation, "instructed": gen.AppKeysScopesHostUsesInstructed_Operation} {
		for _, field := range []string{"actions", "operationIds"} {
			if !strings.Contains(q, field) {
				t.Errorf("%s: the query does not select %s", name, field)
			}
		}
	}
}

func TestAppKeyHostUsesJSONCarriesBothListsAndTheFirst4177(t *testing.T) {
	srv, _, _ := keyServerCapture(t, 200, keysUses4177)
	r := runKeyArgs(t, srv, "list", app1223, "--scopes", "--host-uses", "5", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	var rows []struct {
		HostUses []map[string]any `json:"hostUses"`
	}
	if err := json.Unmarshal([]byte(r.out), &rows); err != nil || len(rows) != 1 || len(rows[0].HostUses) != 3 {
		t.Fatalf("json: %v\n%s", err, r.out)
	}
	u := rows[0].HostUses
	same := func(got any, want ...string) bool {
		l, ok := got.([]any)
		if !ok || len(l) != len(want) {
			return false
		}
		for i := range want {
			if l[i] != want[i] {
				return false
			}
		}
		return true
	}
	if !same(u[0]["actions"], "read", "collect", "task_write") || !same(u[0]["operationIds"], "op_a", "op_b") {
		t.Errorf("use 0 lists = %v", u[0])
	}
	if u[0]["action"] != "read" || u[0]["operationId"] != "op_a" {
		t.Errorf("action and operationId stay the first, for existing readers: %v", u[0])
	}
	// A use with no operation names an empty list (never null), operationId stays null.
	if !same(u[1]["operationIds"]) || u[1]["operationId"] != nil || !same(u[1]["actions"], "register") {
		t.Errorf("use 1 = %v", u[1])
	}
}

func TestAppKeyHostUsesTextPrintsEveryActionAndOperation4177(t *testing.T) {
	srv, _, _ := keyServerCapture(t, 200, keysUses4177)
	r := runKeyArgs(t, srv, "list", app1223, "--scopes", "--host-uses", "5")
	if r.err != nil {
		t.Fatal(r.err)
	}
	for _, want := range []string{"read, collect, task_write", "op_a, op_b", "op_c"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("text lacks %q:\n%s", want, r.out)
		}
	}
}

// An action value the CLI does not know (server#7897 adds "call", with a null count and refusedCode) is shown as
// it is, not refused.
func TestAppKeyHostUsesShowsAnUnknownActionAsItIs4177(t *testing.T) {
	body := strings.Replace(keysUses4177, `"actions":["call"]`, `"actions":["call","some_future_action"]`, 1)
	srv, _, _ := keyServerCapture(t, 200, body)
	r := runKeyArgs(t, srv, "list", app1223, "--scopes", "--host-uses", "5")
	if r.err != nil || !strings.Contains(r.out, "call, some_future_action") {
		t.Fatalf("err=%v\n%s", r.err, r.out)
	}
	j := runKeyArgs(t, srv, "list", app1223, "--scopes", "--host-uses", "5", "--json")
	if j.err != nil || !strings.Contains(j.out, `"some_future_action"`) {
		t.Fatalf("err=%v\n%s", j.err, j.out)
	}
}

// A use recorded before #6234 reads [action] and [operationId]: it renders as the single value it was.
func TestAppKeyHostUsesOldRowsReadAsOneValue4177(t *testing.T) {
	body := `{"data":{"appKeysPage":{"items":[{"id":"key_1","keyPreview":"hdr_app_AAAA…1111","label":null,"createdAt":"2026-12-01T00:00:00Z","lastUsedAt":null,"revokedAt":null,"scopes":[],
 "hostUsesPage":{"items":[{"hostId":"orca1","action":"collect","actions":["collect"],"count":3,"operationId":"op_old","operationIds":["op_old"],"refusedCode":null,"usedAt":"2026-10-03T00:00:00Z"}],"total":1,"hasMore":false}}],"total":1,"hasMore":false,"nextCursor":null}}}`
	srv, _, _ := keyServerCapture(t, 200, body)
	r := runKeyArgs(t, srv, "list", app1223, "--scopes", "--host-uses", "5")
	if r.err != nil || !strings.Contains(r.out, "collect") || !strings.Contains(r.out, "op_old") || strings.Contains(r.out, ",") {
		t.Fatalf("err=%v\n%s", r.err, r.out)
	}
}

// A server from before hadron-server#7468 rejects the lists by validation, naming only those fields: the command says
// what to do (exit 1, as for a server without hostUsesPage) and prints nothing; it does not show the first action alone
// as if it were the whole use.
func TestAppKeyHostUsesOlderServerWithoutTheListsIsRefusedClearly4177(t *testing.T) {
	refused := `{"errors":[` +
		`{"message":"Cannot query field \"actions\" on type \"HostKeyUse\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},` +
		`{"message":"Cannot query field \"operationIds\" on type \"HostKeyUse\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	srv, _, _ := keyServerCapture(t, 200, refused)
	r := runKeyArgs(t, srv, "list", app1223, "--scopes", "--host-uses", "5")
	if r.err == nil || exitCodeFor(r.err) != 1 || !strings.Contains(r.err.Error(), "0.119.0") || strings.Contains(r.err.Error(), "Cannot query field") {
		t.Fatalf("want the exit-1 older-server sentence naming 0.119.0, got %v", r.err)
	}
	if r.out != "" {
		t.Errorf("nothing may be printed: %q", r.out)
	}
	// Without --host-uses the query never asks for the lists, so such a server still lists keys.
	plain := runKeyArgs(t, srv, "list", app1223, "--scopes")
	if strings.Contains(gen.AppKeysScopesHostUses_Operation, "hostUsesPage") && plain.err != nil && strings.Contains(plain.err.Error(), "0.119.0") {
		t.Errorf("--scopes without --host-uses must not need the lists: %v", plain.err)
	}
}
