package cmd

import (
	"encoding/json"
	"fmt"
	"github.com/hadron-memory/hadron-cli/internal/cmd/team"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// cli#3985: both inventories follow the server's cursor (cor:api:120:05), not
// offsets. The short first page and deliberately wrong total distinguish
// cursor-driven traversal from short-page and total-driven truncation; the
// fixture answers by the `after` it is sent and ignores any offset, so a client
// still paging by offset re-reads the first page.
func TestKeyPagination1547(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		args        []string
	}{
		{"tokens", "myUserApiKeys", []string{"auth", "token", "list"}},
		{"hidden tokens", "myUserApiKeys", []string{"auth", "token", "list", "--include-hidden"}},
		{"metadata", "appKeys", []string{"app", "key", "list", appRead1057}},
		{"scopes", "appKeys", []string{"app", "key", "list", appRead1057, "--scopes"}},
		{"host uses", "appKeys", []string{"app", "key", "list", appRead1057, "--scopes", "--host-uses", "2"}},
		{"instructed metadata", "appKeys", []string{"app", "key", "list", appRead1057, "--instruction", "task:" + taskRef1592}},
		{"instructed scopes", "appKeys", []string{"app", "key", "list", appRead1057, "--scopes", "--instruction", "task:" + taskRef1592}},
		{"instructed host uses", "appKeys", []string{"app", "key", "list", appRead1057, "--scopes", "--host-uses", "2", "--instruction", "task:" + taskRef1592}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			afters := []any{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Query     string
					Variables map[string]any
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				if strings.HasPrefix(tc.name, "instructed") {
					want := map[string]any{"kind": "TASK", "ref": taskRef1592}
					if !reflect.DeepEqual(req.Variables["instruction"], want) || r.Header.Get("X-Hadron-Session") != "s-new" {
						t.Error("page lost instruction/session")
					}
				} else if _, ok := req.Variables["instruction"]; ok || r.Header.Get("X-Hadron-Session") != "" {
					t.Error("ordinary page acquired instruction/session")
				}
				if strings.Contains(tc.name, "host uses") && req.Variables["usesLimit"] != float64(2) {
					t.Error("host-use bound lost")
				}
				if _, ok := req.Variables["offset"]; ok {
					t.Error("a cursor read sent an offset")
				}
				var after any
				if v, ok := req.Variables["after"]; ok {
					after = v
				}
				mu.Lock()
				afters = append(afters, after)
				mu.Unlock()
				offset := map[any]int{nil: 0, "cursor-1": 1, "cursor-2": 2}[after]
				paged := strings.Contains(req.Query, tc.field+"Page(")
				if paged && req.Variables["limit"] != float64(20) {
					t.Errorf("limit=%v", req.Variables["limit"])
				}
				if strings.Contains(tc.name, "hidden") && req.Variables["includeHidden"] != true {
					t.Error("includeHidden lost")
				}
				if len(afters) > 3 {
					t.Error("read beyond the end of the cursor")
					fmt.Fprint(w, `{"errors":[{"message":"fixture exhausted"}]}`)
					return
				}
				row := fmt.Sprintf(`{"id":"key-%d","keyPreview":"preview","createdAt":"2026-01-01T00:00:00Z","issuedVia":"cli","scopes":[],"hostUsesPage":{"items":[],"total":0,"hasMore":false}}`, offset)
				w.Header().Set("Content-Type", "application/json")
				if paged {
					next := "null"
					if offset < 2 {
						next = fmt.Sprintf("%q", fmt.Sprintf("cursor-%d", offset+1))
					}
					fmt.Fprintf(w, `{"data":{"%sPage":{"items":[%s],"total":0,"hasMore":%t,"nextCursor":%s}}}`, tc.field, row, offset < 2, next)
				} else {
					fmt.Fprintf(w, `{"data":{"%s":[%s]}}`, tc.field, row)
				}
			}))
			defer srv.Close()
			if strings.HasPrefix(tc.name, "instructed") {
				teamGitDir(t)
				writeTeamBindingIn(t, os.Getenv(team.GitDirEnv), srv.URL)
			}
			f, out := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append(append([]string{}, tc.args...), "--json", "--server", srv.URL))
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			var rows []map[string]any
			if err := json.Unmarshal([]byte(out.String()), &rows); err != nil {
				t.Fatal(err)
			}
			if len(rows) != 3 {
				t.Fatalf("truncated inventory: rows=%d want3; %s", len(rows), out.String())
			}
			for i, row := range rows {
				if row["id"] != fmt.Sprintf("key-%d", i) {
					t.Errorf("row%d=%v", i, row)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(afters, []any{nil, "cursor-1", "cursor-2"}) {
				t.Errorf("after values=%v, want none then each page's nextCursor", afters)
			}
		})
	}
}

func TestKeyPagination1547FailsWithoutPartialOutput(t *testing.T) {
	for _, args := range [][]string{
		{"auth", "token", "list"},
		{"app", "key", "list", appRead1057},
		{"app", "key", "list", appRead1057, "--scopes"},
		{"app", "key", "list", appRead1057, "--scopes", "--host-uses", "2"},
		{"app", "key", "list", appRead1057, "--instruction", "task:" + taskRef1592},
		{"app", "key", "list", appRead1057, "--scopes", "--instruction", "task:" + taskRef1592},
		{"app", "key", "list", appRead1057, "--scopes", "--host-uses", "2", "--instruction", "task:" + taskRef1592},
	} {
		for _, failure := range []string{"error", "missing page", "empty page with cursor", "more without cursor", "cursor without more", "repeated cursor", "repeated ID"} {
			t.Run(strings.Join(args, "/")+"/"+failure, func(t *testing.T) {
				var mu sync.Mutex
				calls := 0
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					calls++
					n := calls
					mu.Unlock()
					w.Header().Set("Content-Type", "application/json")
					field := "appKeysPage"
					if args[0] == "auth" {
						field = "myUserApiKeysPage"
					}
					if n > 3 {
						t.Error("pagination did not stop")
						fmt.Fprint(w, `{"errors":[{"message":"loop"}]}`)
						return
					}
					if n == 1 {
						fmt.Fprintf(w, `{"data":{"%s":{"items":[{"id":"first","createdAt":"2026-01-01T00:00:00Z"}],"total":0,"hasMore":true,"nextCursor":"cursor-1"}}}`, field)
						return
					}
					switch failure {
					case "error":
						fmt.Fprint(w, `{"errors":[{"message":"later page refused","extensions":{"code":"FORBIDDEN"}}]}`)
					case "repeated cursor":
						fmt.Fprintf(w, `{"data":{"%s":{"items":[{"id":"second","createdAt":"2026-01-01T00:00:00Z"}],"total":0,"hasMore":true,"nextCursor":"cursor-1"}}}`, field)
					case "repeated ID":
						fmt.Fprintf(w, `{"data":{"%s":{"items":[{"id":"first","createdAt":"2026-01-01T00:00:00Z"}],"total":0,"hasMore":false,"nextCursor":null}}}`, field)
					case "more without cursor":
						fmt.Fprintf(w, `{"data":{"%s":{"items":[{"id":"second","createdAt":"2026-01-01T00:00:00Z"}],"total":0,"hasMore":true,"nextCursor":null}}}`, field)
					case "cursor without more":
						fmt.Fprintf(w, `{"data":{"%s":{"items":[{"id":"second","createdAt":"2026-01-01T00:00:00Z"}],"total":0,"hasMore":false,"nextCursor":"cursor-2"}}}`, field)
					case "missing page":
						fmt.Fprintf(w, `{"data":{"%s":null}}`, field)
					case "empty page with cursor":
						fmt.Fprintf(w, `{"data":{"%s":{"items":[],"total":0,"hasMore":true,"nextCursor":"cursor-2"}}}`, field)
					}
				}))
				defer srv.Close()
				instructed := false
				for _, arg := range args {
					if arg == "--instruction" {
						instructed = true
					}
				}
				if instructed {
					teamGitDir(t)
					writeTeamBindingIn(t, os.Getenv(team.GitDirEnv), srv.URL)
				}
				f, out := testFactory(t)
				root := NewRootCmd(f)
				root.SetArgs(append(append([]string{}, args...), "--json", "--server", srv.URL))
				err := root.Execute()
				if err == nil || out.Len() != 0 {
					t.Fatalf("error=%v partial output=%s", err, out.String())
				}
				wantCode := 1
				if failure == "error" {
					wantCode = 8
				}
				if code := renderFailure(f, append(args, "--json"), err); code != wantCode {
					t.Errorf("exit=%d want%d", code, wantCode)
				}
				var envelope struct {
					Error struct {
						Code       int    `json:"code"`
						ServerCode string `json:"serverCode"`
					} `json:"error"`
				}
				if e := json.Unmarshal([]byte(out.String()), &envelope); e != nil {
					t.Fatal(e)
				}
				if envelope.Error.Code != wantCode {
					t.Errorf("error envelope=%s", out.String())
				}
				keepsServerCode := instructed
				for _, arg := range args {
					if arg == "--scopes" {
						keepsServerCode = true
					}
				}
				if keepsServerCode && failure == "error" && envelope.Error.ServerCode != "FORBIDDEN" {
					t.Errorf("lost serverCode: %s", out.String())
				}
				mu.Lock()
				defer mu.Unlock()
				if calls != 2 {
					t.Errorf("requests=%d want2", calls)
				}
			})
		}
	}
}

// cli#3985: keys created and revoked between two pages are not an error. The
// cursor continues after the last row seen (cor:api:120:05), so a key present
// throughout is listed once, a key revoked mid-read is simply gone, and a key
// created mid-read sorts newest-first before the pages already read, so it is
// not listed. The fixture mutates its key set between the pages and the test
// compares the ids and the cursor sent back.
func TestKeyPaginationCursorSurvivesChurn3985(t *testing.T) {
	for _, tc := range []struct {
		field string
		args  []string
	}{
		{"myUserApiKeysPage", []string{"auth", "token", "list"}},
		{"appKeysPage", []string{"app", "key", "list", appRead1057}},
	} {
		t.Run(tc.field, func(t *testing.T) {
			var mu sync.Mutex
			keys := []string{"A", "B", "C", "D"} // newest first
			afters := []any{}
			row := func(id string) string {
				return fmt.Sprintf(`{"id":"%s","keyPreview":"p","createdAt":"2026-01-01T00:00:00Z","issuedVia":"cli"}`, id)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Variables map[string]any }
				_ = json.NewDecoder(r.Body).Decode(&req)
				w.Header().Set("Content-Type", "application/json")
				mu.Lock()
				defer mu.Unlock()
				after, has := req.Variables["after"]
				if !has {
					after = nil
				}
				afters = append(afters, after)
				if after == nil {
					fmt.Fprintf(w, `{"data":{"%s":{"items":[%s,%s],"total":%d,"hasMore":true,"nextCursor":"after-B"}}}`, tc.field, row("A"), row("B"), len(keys))
					// Between the pages: C is revoked, N is created (newest first).
					keys = []string{"N", "A", "B", "D"}
					return
				}
				if after != "after-B" {
					fmt.Fprint(w, `{"errors":[{"message":"unknown cursor"}]}`)
					return
				}
				fmt.Fprintf(w, `{"data":{"%s":{"items":[%s],"total":%d,"hasMore":false,"nextCursor":null}}}`, tc.field, row("D"), len(keys)+1)
			}))
			defer srv.Close()
			f, out := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append(append([]string{}, tc.args...), "--json", "--server", srv.URL))
			if err := root.Execute(); err != nil {
				t.Fatalf("keys changing between pages must not fail a cursor read: %v", err)
			}
			var rows []map[string]any
			if err := json.Unmarshal([]byte(out.String()), &rows); err != nil {
				t.Fatal(err)
			}
			ids := []any{}
			for _, r := range rows {
				ids = append(ids, r["id"])
			}
			if !reflect.DeepEqual(ids, []any{"A", "B", "D"}) {
				t.Errorf("ids=%v, want A B D (C revoked mid-read gone, N created mid-read not listed)", ids)
			}
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(afters, []any{nil, "after-B"}) {
				t.Errorf("after values=%v, want none then the first page's cursor", afters)
			}
		})
	}
}

// cli#3985: a server that predates the cursor refuses the document; the read
// fails with no output, after one request, and never falls back to offsets.
func TestKeyPaginationOldServerRefused3985(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"tokens", []string{"auth", "token", "list"}},
		{"app keys", []string{"app", "key", "list", appRead1057}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var req struct{ Variables map[string]any }
				_ = json.NewDecoder(r.Body).Decode(&req)
				if _, ok := req.Variables["offset"]; ok {
					t.Error("fell back to an offset read")
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"errors":[{"message":"Cannot query field \"nextCursor\" on type \"KeyPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`)
			}))
			defer srv.Close()
			f, out := testFactory(t)
			root := NewRootCmd(f)
			args := append(append([]string{}, tc.args...), "--json", "--server", srv.URL)
			root.SetArgs(args)
			err := root.Execute()
			if err == nil || out.Len() != 0 {
				t.Fatalf("error=%v output=%s", err, out.String())
			}
			// A validation refusal maps to exit 2 (api.MapError), never a fallback.
			if code := renderFailure(f, args, err); code != 2 {
				t.Errorf("exit=%d want 2", code)
			}
			if calls != 1 {
				t.Errorf("requests=%d want 1", calls)
			}
		})
	}
}

// cli#3985: the first page omits `after` rather than sending null, for the
// documents it drives (a null is "clear" on the wire's reading of optional variables).
func TestKeyPaginationFirstPageOmitsAfter3985(t *testing.T) {
	for _, args := range [][]string{
		{"auth", "token", "list"},
		{"auth", "token", "list", "--include-hidden"},
		{"app", "key", "list", appRead1057},
	} {
		t.Run(strings.Join(args, "/"), func(t *testing.T) {
			var raw string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Variables map[string]json.RawMessage }
				_ = json.NewDecoder(r.Body).Decode(&req)
				if _, ok := req.Variables["after"]; ok {
					raw = string(req.Variables["after"])
					t.Errorf("first page sent after=%s; want the key omitted", raw)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"data":{"myUserApiKeysPage":{"items":[],"total":0,"hasMore":false,"nextCursor":null},"appKeysPage":{"items":[],"total":0,"hasMore":false,"nextCursor":null}}}`)
			}))
			defer srv.Close()
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append(append([]string{}, args...), "--json", "--server", srv.URL))
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestKeyPagination1547HelpDescribesCursorReads(t *testing.T) {
	for _, args := range [][]string{{"auth", "token", "list", "--help"}, {"app", "key", "list", "--help"}} {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"server's cursor", "neither skipped nor listed twice", "may be missing", "0.94.0", "partial inventory", "never read"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%v help lacks %q", args, want)
			}
		}
	}
}
