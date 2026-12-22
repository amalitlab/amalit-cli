package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// hadron-cli#4361: the P3 follow-ups of #4360. Each pin fails when the code it guards is removed.

// usesBody4361 is a key with one use whose lists and singular fields are given as raw JSON.
func usesBody4361(use string) string {
	return `{"data":{"appKeysPage":{"items":[{"id":"key_1","keyPreview":"hdr_app_AAAA…1111","label":null,"createdAt":"2026-12-01T00:00:00Z","lastUsedAt":null,"revokedAt":null,"scopes":[],
 "hostUsesPage":{"items":[` + use + `],"total":1,"hasMore":false}}],"total":1,"hasMore":false,"nextCursor":null}}}`
}

// A use recorded before #6234 reads one value: its lists hold the one action and the one operation, and the text shows
// that value alone, in its cells.
func TestAppKeyHostUsesSingleValueListsShowOneValue4361(t *testing.T) {
	srv, _, _ := keyServerCapture(t, 200, usesBody4361(`{"hostId":"orca1","action":"collect","actions":["collect"],"count":3,"operationId":"op_old","operationIds":["op_old"],"refusedCode":null,"usedAt":"2026-10-03T00:00:00Z"}`))
	r := runKeyArgs(t, srv, "list", app1223, "--scopes", "--host-uses", "5")
	if r.err != nil {
		t.Fatal(r.err)
	}
	cells := useRowCells4361(t, r.out)
	if cells[1] != "collect" || cells[2] != "op_old" {
		t.Errorf("ACTIONS and OPERATIONS cells = %q, %q; want collect and op_old alone", cells[1], cells[2])
	}
}

// useRowCells4361 is the first use row of the text table, split on runs of two or more spaces (the table's padding; a
// value joined with ", " keeps its single spaces).
func useRowCells4361(t *testing.T, out string) []string {
	t.Helper()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "HOST") && i+1 < len(lines) {
			return strings.Fields(strings.NewReplacer("  ", "\t").Replace(strings.TrimSpace(lines[i+1])))
		}
	}
	t.Fatalf("no use table in:\n%s", out)
	return nil
}

// The lists are absent or null: --json still carries [] (never null), and the table falls back to the singular
// fields (an empty actions list reads as action; empty operationIds as operationId, or "-" when there is none).
func TestAppKeyHostUsesAbsentListsAreEmptyAndFallBack4361(t *testing.T) {
	for name, use := range map[string]string{
		"absent": `{"hostId":"orca1","action":"collect","count":3,"operationId":"op_x","refusedCode":null,"usedAt":"2026-10-03T00:00:00Z"}`,
		"null":   `{"hostId":"orca1","action":"collect","actions":null,"count":3,"operationId":"op_x","operationIds":null,"refusedCode":null,"usedAt":"2026-10-03T00:00:00Z"}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv, _, _ := keyServerCapture(t, 200, usesBody4361(use))
			j := runKeyArgs(t, srv, "list", app1223, "--scopes", "--host-uses", "5", "--json")
			if j.err != nil {
				t.Fatal(j.err)
			}
			var rows []struct {
				HostUses []map[string]any `json:"hostUses"`
			}
			if err := json.Unmarshal([]byte(j.out), &rows); err != nil || len(rows) != 1 || len(rows[0].HostUses) != 1 {
				t.Fatalf("json: %v\n%s", err, j.out)
			}
			u := rows[0].HostUses[0]
			for _, k := range []string{"actions", "operationIds"} {
				if l, ok := u[k].([]any); !ok || len(l) != 0 {
					t.Errorf("%s must be [] (never null or absent), got %#v", k, u[k])
				}
			}
			r := runKeyArgs(t, srv, "list", app1223, "--scopes", "--host-uses", "5")
			if r.err != nil {
				t.Fatal(r.err)
			}
			if c := useRowCells4361(t, r.out); c[1] != "collect" || c[2] != "op_x" {
				t.Errorf("an empty list falls back to the singular value: cells %q", c)
			}
		})
	}
	// No operation at all: "-".
	srv, _, _ := keyServerCapture(t, 200, usesBody4361(`{"hostId":"orca1","action":"register","actions":["register"],"count":1,"operationId":null,"operationIds":[],"refusedCode":null,"usedAt":"2026-10-03T00:00:00Z"}`))
	r := runKeyArgs(t, srv, "list", app1223, "--scopes", "--host-uses", "5")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if c := useRowCells4361(t, r.out); c[2] != "-" {
		t.Errorf("no operation reads -, cells %q", c)
	}
}

// olderServer4361 answers as a server from before hadron-server#7468: a document selecting actions or operationIds is
// rejected by validation naming only those fields, any other document is answered. It records every query it saw.
func olderServer4361(t *testing.T, ok string) (*httptest.Server, func() []string) {
	t.Helper()
	var (
		mu   sync.Mutex
		seen []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query string `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		seen = append(seen, req.Query)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(req.Query, "actions") || strings.Contains(req.Query, "operationIds") {
			_, _ = w.Write([]byte(`{"errors":[` +
				`{"message":"Cannot query field \"actions\" on type \"HostKeyUse\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},` +
				`{"message":"Cannot query field \"operationIds\" on type \"HostKeyUse\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`))
			return
		}
		_, _ = w.Write([]byte(ok))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

// Both operations (plain and instructed) refuse an older server the same way: exit 1, the sentence naming 0.119.0, no
// raw validation text, nothing printed. The refusal names both fields on purpose: hadron-server#7468 added them together,
// so a server that lacks one lacks the other. Without --host-uses the document never selects them, so a server that
// refuses the lists still lists the keys.
func TestAppKeyHostUsesOlderServerRefusesBothOperations4361(t *testing.T) {
	for _, name := range []string{"plain", "instructed"} {
		t.Run(name, func(t *testing.T) {
			srv, seen := olderServer4361(t, keysScopes1333)
			r := hostUsesRun3134(t, name, srv, "list", app1223, "--scopes", "--host-uses", "5")
			if r.err == nil || exitCodeFor(r.err) != 1 || !strings.Contains(r.err.Error(), "0.119.0") || strings.Contains(r.err.Error(), "Cannot query field") {
				t.Fatalf("want the exit-1 older-server sentence naming 0.119.0, got %v", r.err)
			}
			if r.out != "" {
				t.Errorf("nothing may be printed: %q", r.out)
			}
			if len(seen()) != 1 || !strings.Contains(seen()[0], "operationIds") {
				t.Errorf("exactly one request selecting the lists: %v", seen())
			}
			// The same server, without --host-uses: keys are listed.
			plain := hostUsesRun3134(t, name, srv, "list", app1223, "--scopes")
			if plain.err != nil {
				t.Errorf("--scopes without --host-uses must not need the lists: %v", plain.err)
			}
		})
	}
}
