package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// cli#4478: the five list commands read the server's paged twins. Every test here answers ONLY the page operation,
// so on main (which reads the old field) each one fails on its own assertion.

type pagedCall4478 struct {
	Op   string
	Vars map[string]any
}

// pagedServer4478 answers by operation name with a function of the request variables, and records every call.
func pagedServer4478(t *testing.T, answer func(op string, vars map[string]any) string) (*httptest.Server, func() []pagedCall4478) {
	t.Helper()
	var mu sync.Mutex
	var calls []pagedCall4478
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/capabilities" {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		var body struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls = append(calls, pagedCall4478{body.OperationName, body.Variables})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer(body.OperationName, body.Variables)))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []pagedCall4478 { mu.Lock(); defer mu.Unlock(); return append([]pagedCall4478(nil), calls...) }
}

// pageOf4478 builds a page answer: `n` rows starting at `from`, with total and hasMore as given.
func pageOf4478(field string, item func(i int) string, from, n, total int, hasMore bool) string {
	rows := make([]string, 0, n)
	for i := from; i < from+n; i++ {
		rows = append(rows, item(i))
	}
	return fmt.Sprintf(`{"data":{"%s":{"items":[%s],"total":%d,"hasMore":%t}}}`, field, strings.Join(rows, ","), total, hasMore)
}

func intVar4478(vars map[string]any, name string) int {
	v, _ := vars[name].(float64)
	return int(v)
}

const aiConfigItem4478 = `{"id":"c%d","name":"n%d","ownerType":"APP","ownerId":"o","provider":"openai","model":"m","hasApiKey":false,"apiKeyPreview":null,"params":null,"enabled":true,"createdAt":"2026-01-01T00:00:00Z","updatedAt":null,"urn":null}`

// The four commands that read a list in full with no paging flag.
var pagedLists4478 = []struct {
	name, op, field, minServer string
	args                       []string
	item                       func(i int) string
}{
	{"calendar list", "CalendarListPage", "calendarsPage", "0.130.0", []string{"calendar", "list", "--connection", "conn"},
		func(i int) string {
			return fmt.Sprintf(`{"id":"cal%d","name":"C%d","description":null,"timeZone":null,"isPrimary":false,"canEdit":true}`, i, i)
		}},
	{"email folders", "EmailFoldersPage", "exchangeFoldersPage", "0.130.0", []string{"email", "folders", "--connection", "conn"},
		func(i int) string {
			return fmt.Sprintf(`{"id":"f%d","displayName":"F%d","totalItemCount":1,"unreadItemCount":0}`, i, i)
		}},
	{"mcp-server tools", "McpServerToolsPage", "mcpServerToolsPage", "0.130.0", []string{"mcp-server", "tools", "mcp_1"},
		func(i int) string {
			return fmt.Sprintf(`{"name":"t%d","description":null,"runToolName":"mcp__s__t%d","inputSchema":null}`, i, i)
		}},
	{"ai-config list", "ResolveAiServiceConfigsPageWithUrn", "resolveAiServiceConfigsPage", "0.128.0", []string{"ai-config", "list", "--app", "acme.com:app"},
		func(i int) string { return fmt.Sprintf(aiConfigItem4478, i, i) }},
}

func run4478(t *testing.T, srvURL string, args ...string) (string, string, error) {
	t.Helper()
	f, out := testFactory(t)
	r := NewRootCmd(f)
	r.SetArgs(append(args, "--server", srvURL))
	err := r.Execute()
	return out.String(), f.IOStreams.ErrOut.(*strings.Builder).String(), err
}

// No paging flag: the command reads to the end, 200 rows a request, the offset advanced by the rows received, and
// prints the same bare array as before.
func TestPagedListsReadToTheEnd4478(t *testing.T) {
	for _, tc := range pagedLists4478 {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := pagedServer4478(t, func(op string, vars map[string]any) string {
				if op != tc.op {
					return `{"errors":[{"message":"unexpected operation ` + op + `"}]}`
				}
				off := intVar4478(vars, "offset")
				if off == 0 {
					return pageOf4478(tc.field, tc.item, 0, 3, 5, true)
				}
				return pageOf4478(tc.field, tc.item, 3, 2, 5, false)
			})
			out, _, err := run4478(t, srv.URL, append(tc.args, "--json")...)
			if err != nil {
				t.Fatal(err)
			}
			var rows []map[string]any
			if e := json.Unmarshal([]byte(out), &rows); e != nil || len(rows) != 5 {
				t.Fatalf("want a bare array of 5 rows, got %q (%v)", out, e)
			}
			got := calls()
			if len(got) != 2 {
				t.Fatalf("want 2 requests, got %+v", got)
			}
			if l := intVar4478(got[0].Vars, "limit"); l != 200 {
				t.Errorf("first request limit = %v, want 200", got[0].Vars["limit"])
			}
			if o := intVar4478(got[1].Vars, "offset"); o != 3 {
				t.Errorf("second request offset = %v, want 3 (the rows received, not 200)", got[1].Vars["offset"])
			}
		})
	}
}

// --limit/--offset ask for exactly one page: one request, the flags sent as given, and an envelope with the total.
func TestPagedListsOnePage4478(t *testing.T) {
	for _, tc := range pagedLists4478 {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := pagedServer4478(t, func(op string, vars map[string]any) string {
				return pageOf4478(tc.field, tc.item, 2, 2, 9, true)
			})
			out, _, err := run4478(t, srv.URL, append(tc.args, "--limit", "2", "--offset", "2", "--json")...)
			if err != nil {
				t.Fatal(err)
			}
			var env struct {
				Items   []map[string]any `json:"items"`
				Total   int              `json:"total"`
				HasMore bool             `json:"hasMore"`
			}
			if e := json.Unmarshal([]byte(out), &env); e != nil || len(env.Items) != 2 || env.Total != 9 || !env.HasMore {
				t.Fatalf("want {items:2,total:9,hasMore:true}, got %q (%v)", out, e)
			}
			got := calls()
			if len(got) != 1 {
				t.Fatalf("one page is one request, got %+v", got)
			}
			if l := intVar4478(got[0].Vars, "limit"); l != 2 {
				t.Errorf("limit = %v", got[0].Vars["limit"])
			}
			if o := intVar4478(got[0].Vars, "offset"); o != 2 {
				t.Errorf("offset = %v", got[0].Vars["offset"])
			}
			text, _, err := run4478(t, srv.URL, append(tc.args, "--limit", "2", "--offset", "2")...)
			if err != nil || !strings.Contains(text, "showing 2 of 9") || !strings.Contains(text, "--offset 4") {
				t.Fatalf("the text must end with the total and the offset that continues, got %q (%v)", text, err)
			}
		})
	}
}

func TestPagedListsRefuseABadLimitBeforeAnyRequest4478(t *testing.T) {
	for _, tc := range pagedLists4478 {
		for _, bad := range [][]string{{"--limit", "201"}, {"--limit", "-1"}, {"--offset", "-1"}} {
			t.Run(tc.name+" "+strings.Join(bad, " "), func(t *testing.T) {
				srv, calls := pagedServer4478(t, func(string, map[string]any) string { return `{"data":{}}` })
				_, _, err := run4478(t, srv.URL, append(append([]string{}, tc.args...), bad...)...)
				if exitCodeFor(err) != 2 || len(calls()) != 0 || err == nil || !strings.Contains(err.Error(), "takes 0..") {
					t.Fatalf("want usage (2), \"--limit/--offset takes ...\" and no request, got %v, %+v", err, calls())
				}
			})
		}
	}
}

// An empty page that still says hasMore has no next offset: the read stops, loudly, as unavailable (7).
func TestPagedListsRefuseAnEmptyPageThatSaysMore4478(t *testing.T) {
	for _, tc := range pagedLists4478 {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := pagedServer4478(t, func(string, map[string]any) string { return pageOf4478(tc.field, tc.item, 0, 0, 4, true) })
			_, _, err := run4478(t, srv.URL, tc.args...)
			if exitCodeFor(err) != 7 || len(calls()) != 1 || err == nil || !strings.Contains(err.Error(), "empty page") || calls()[0].Op != tc.op {
				t.Fatalf("want unavailable (7) for an empty page after one %s request, got %v, %+v", tc.op, err, calls())
			}
		})
	}
}

// A repeated row is dropped and the reader is told the list moved; the exit stays 0.
func TestPagedListsDropARepeatedRowAndWarn4478(t *testing.T) {
	tc := pagedLists4478[0]
	srv, _ := pagedServer4478(t, func(_ string, vars map[string]any) string {
		if off := intVar4478(vars, "offset"); off == 0 {
			return pageOf4478(tc.field, tc.item, 0, 2, 3, true)
		}
		return pageOf4478(tc.field, tc.item, 1, 2, 3, false) // row 1 again, then row 2
	})
	out, errText, err := run4478(t, srv.URL, append(tc.args, "--json")...)
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if json.Unmarshal([]byte(out), &rows) != nil || len(rows) != 3 {
		t.Fatalf("want 3 distinct rows, got %q", out)
	}
	if !strings.Contains(errText, "warning: the provider's list changed while reading; rows may be missing or repeated") {
		t.Fatalf("want a warning on stderr, got %q", errText)
	}
}

// An older server has no page field: a clear refusal naming the minimum version, and no fallback request.
func TestPagedListsRefuseAnOlderServer4478(t *testing.T) {
	for _, tc := range pagedLists4478 {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := pagedServer4478(t, func(string, map[string]any) string {
				return `{"errors":[{"message":"Cannot query field \"` + tc.field + `\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
			})
			_, _, err := run4478(t, srv.URL, tc.args...)
			if exitCodeFor(err) != 2 || err == nil || !strings.Contains(err.Error(), tc.minServer) {
				t.Fatalf("want usage (2) naming %s, got %v", tc.minServer, err)
			}
			for _, c := range calls() {
				if !strings.Contains(c.Op, "Page") {
					t.Errorf("fell back to %s", c.Op)
				}
			}
		})
	}
}

// mcpServerToolsPage is null for a missing server or a non-member: not found (4), on a later page too.
func TestMcpToolsPageNullIsNotFound4478(t *testing.T) {
	item := pagedLists4478[2].item
	srv, calls := pagedServer4478(t, func(_ string, vars map[string]any) string {
		if off := intVar4478(vars, "offset"); off == 0 {
			return pageOf4478("mcpServerToolsPage", item, 0, 2, 4, true)
		}
		return `{"data":{"mcpServerToolsPage":null}}`
	})
	_, _, err := run4478(t, srv.URL, "mcp-server", "tools", "mcp_1")
	if exitCodeFor(err) != 4 || len(calls()) != 2 {
		t.Fatalf("want not found (4) on the second page, got %v after %d calls", err, len(calls()))
	}
}

// ai-config list: only an owner flag selects the management list; --limit/--offset alone page the resolved list.
func TestAIConfigLimitAloneSelectsTheResolvedList4478(t *testing.T) {
	item := pagedLists4478[3].item
	srv, calls := pagedServer4478(t, func(op string, _ map[string]any) string {
		if op == "ResolveAiServiceConfigsPageWithUrn" {
			return pageOf4478("resolveAiServiceConfigsPage", item, 0, 2, 2, false)
		}
		return `{"errors":[{"message":"unexpected operation ` + op + `"}]}`
	})
	_, _, err := run4478(t, srv.URL, "ai-config", "list", "--app", "acme.com:app", "--limit", "5", "--json")
	if err != nil {
		t.Fatal(err)
	}
	got := calls()
	if len(got) != 1 || got[0].Op != "ResolveAiServiceConfigsPageWithUrn" {
		t.Fatalf("want one resolved page read, got %+v", got)
	}
	if l := intVar4478(got[0].Vars, "limit"); l != 5 {
		t.Errorf("limit = %v", got[0].Vars["limit"])
	}
}

func TestAIConfigOwnerFlagStillSelectsTheManagementList4478(t *testing.T) {
	srv, calls := pagedServer4478(t, func(op string, _ map[string]any) string {
		return `{"data":{"aiServiceConfigs":{"items":[],"total":0}}}`
	})
	_, _, err := run4478(t, srv.URL, "ai-config", "list", "--owner-type", "APP", "--owner-id", "acme.com:app", "--limit", "5", "--json")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range calls() {
		if strings.HasPrefix(c.Op, "ResolveAiServiceConfigsPage") {
			t.Fatalf("an owner flag must keep the management list, got %s", c.Op)
		}
	}
}

// ai-config list --with-endpoints reads the page too (the page's items carry the endpoint fields).
func TestAIConfigWithEndpointsReadsThePage4478(t *testing.T) {
	item := func(i int) string {
		return fmt.Sprintf(`{"id":"c%d","name":"n%d","ownerType":"APP","ownerId":"o","provider":"openai","model":"m","hasApiKey":false,"apiKeyPreview":null,"params":null,"endpoint":null,"effectiveEndpoint":"https://api.example","enabled":true,"createdAt":"2026-01-01T00:00:00Z","updatedAt":null,"urn":null}`, i, i)
	}
	srv, calls := pagedServer4478(t, func(op string, _ map[string]any) string {
		if op == "ResolveAiServiceConfigsPageWithEndpointAndUrn" {
			return pageOf4478("resolveAiServiceConfigsPage", item, 0, 2, 2, false)
		}
		return `{"errors":[{"message":"unexpected operation ` + op + `"}]}`
	})
	out, _, err := run4478(t, srv.URL, "ai-config", "list", "--app", "acme.com:app", "--with-endpoints", "--json")
	if err != nil || !strings.Contains(out, "https://api.example") || len(calls()) != 1 {
		t.Fatalf("want the endpoint page read once, got %q %v %+v", out, err, calls())
	}
}

const chatMsg4478 = `{"seq":%d,"role":"user","content":"m%d","createdAt":"2026-01-01T00:00:00Z","sentByApp":null}`

func chatPage4478(from, n, total int, hasMore bool) string {
	rows := []string{}
	for i := from; i < from+n; i++ {
		rows = append(rows, fmt.Sprintf(chatMsg4478, i, i))
	}
	return fmt.Sprintf(`{"data":{"chatHistoryPage":{"items":[%s],"total":%d,"hasMore":%t}}}`, strings.Join(rows, ","), total, hasMore)
}

// conversation history keeps its own shape: newest 20 with no flag, one request, an object; total and hasMore are
// added, and nextBeforeSeq follows hasMore (it was "the window came back full").
func TestConversationHistoryReadsThePage4478(t *testing.T) {
	srv, calls := pagedServer4478(t, func(op string, _ map[string]any) string {
		if op != "ConversationHistoryPage" {
			return `{"errors":[{"message":"unexpected operation ` + op + `"}]}`
		}
		return chatPage4478(5, 3, 40, true)
	})
	out, _, err := run4478(t, srv.URL, "conversation", "history", "chat1", "--limit", "3", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var o struct {
		Messages      []map[string]any `json:"messages"`
		Total         *int             `json:"total"`
		HasMore       *bool            `json:"hasMore"`
		NextBeforeSeq *int             `json:"nextBeforeSeq"`
	}
	if e := json.Unmarshal([]byte(out), &o); e != nil || len(o.Messages) != 3 || o.Total == nil || *o.Total != 40 || o.HasMore == nil || !*o.HasMore || o.NextBeforeSeq == nil || *o.NextBeforeSeq != 5 {
		t.Fatalf("want an object with total 40, hasMore true, nextBeforeSeq 5, got %q (%v)", out, e)
	}
	got := calls()
	if len(got) != 1 {
		t.Fatalf("one window is one request, got %+v", got)
	}
	if _, has := got[0].Vars["offset"]; has {
		t.Errorf("the chat page has no offset, sent %v", got[0].Vars["offset"])
	}
}

func TestConversationHistoryNoMoreMeansNoCursor4478(t *testing.T) {
	// A full window with hasMore false: the old rule would have offered a cursor.
	srv, _ := pagedServer4478(t, func(string, map[string]any) string { return chatPage4478(1, 3, 3, false) })
	out, _, err := run4478(t, srv.URL, "conversation", "history", "chat1", "--limit", "3", "--json")
	if err != nil || !strings.Contains(out, `"nextBeforeSeq": null`) || !strings.Contains(out, `"hasMore": false`) {
		t.Fatalf("hasMore false must leave nextBeforeSeq null, got %q (%v)", out, err)
	}
}

func TestConversationHistoryRefusesAnOlderServer4478(t *testing.T) {
	srv, _ := pagedServer4478(t, func(string, map[string]any) string {
		return `{"errors":[{"message":"Cannot query field \"chatHistoryPage\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	})
	_, _, err := run4478(t, srv.URL, "conversation", "history", "chat1")
	if exitCodeFor(err) != 2 || err == nil || !strings.Contains(err.Error(), "0.129.0") {
		t.Fatalf("want usage (2) naming 0.129.0, got %v", err)
	}
}

// --limit 0 asks for the count only: an empty page with hasMore is what was asked for, so the text prints the total
// and no fault line; a page holding the whole list prints no footer (the issue's "showing N of T when N < T").
func TestPagedListsCountOnlyAndWholePage4478(t *testing.T) {
	means := map[string]string{
		"calendar list":    "calendars the provider returned for this request",
		"email folders":    "folders the provider returned for this request",
		"mcp-server tools": "tools a run could call",
		"ai-config list":   "configs you may list",
	}
	for _, tc := range pagedLists4478 {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := pagedServer4478(t, func(_ string, vars map[string]any) string {
				if _, has := vars["limit"]; has && intVar4478(vars, "limit") == 0 {
					// A server that sends rows anyway: the command must still print none.
					return pageOf4478(tc.field, tc.item, 0, 2, 7, true)
				}
				return pageOf4478(tc.field, tc.item, 0, 2, 2, false)
			})
			out, _, err := run4478(t, srv.URL, append(append([]string{}, tc.args...), "--limit", "0")...)
			want := "total 7 (" + means[tc.name] + "); --limit 0 reads the count only\n"
			if tc.name == "calendar list" {
				want = "connection: \"conn\" (from --connection)\n" + want
			}
			if err != nil || out != want {
				t.Fatalf("--limit 0 must print exactly the count:\n got %q\nwant %q (%v)", out, want, err)
			}
			out, _, err = run4478(t, srv.URL, append(append([]string{}, tc.args...), "--limit", "5")...)
			if err != nil || strings.Contains(out, "showing") || strings.Contains(out, "more follow") {
				t.Fatalf("a page holding the whole list prints no footer: %q (%v)", out, err)
			}
		})
	}
}

// The warning names whose list moved: the MCP server's for mcp-server tools.
func TestMcpToolsDropARepeatedRowNamesTheServer4478(t *testing.T) {
	tc := pagedLists4478[2]
	srv, _ := pagedServer4478(t, func(_ string, vars map[string]any) string {
		if intVar4478(vars, "offset") == 0 {
			return pageOf4478(tc.field, tc.item, 0, 2, 3, true)
		}
		return pageOf4478(tc.field, tc.item, 1, 2, 3, false)
	})
	_, errText, err := run4478(t, srv.URL, tc.args...)
	if err != nil || !strings.Contains(errText, "warning: the MCP server's list changed while reading; rows may be missing or repeated") {
		t.Fatalf("got %q (%v)", errText, err)
	}
}

// The conversation history's older-server fallback refuses a null message too.
func TestConversationHistoryFallbackRefusesANullMessage4478(t *testing.T) {
	srv, _ := pagedServer4478(t, func(op string, _ map[string]any) string {
		if op == "ConversationHistoryPageUnmarked" {
			return `{"data":{"chatHistoryPage":{"items":[null],"total":1,"hasMore":false}}}`
		}
		return `{"errors":[{"message":"Cannot query field \"sentByApp\" on type \"ChatMessage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	})
	_, _, err := run4478(t, srv.URL, "conversation", "history", "chat1")
	if exitCodeFor(err) != 7 {
		t.Fatalf("want unavailable (7), got %v", err)
	}
}

// A null row in a page is a server fault (exit 7), whole or one page, on every list: skipping it would let the next
// request's offset step over a row nobody saw.
func TestPagedListsRefuseANullRow4478(t *testing.T) {
	cases := []struct {
		name, field, msg string
		args             []string
	}{
		{"calendar", "calendarsPage", "incomplete calendar response", pagedLists4478[0].args},
		{"folders", "exchangeFoldersPage", "null folder row", pagedLists4478[1].args},
		{"mcp", "mcpServerToolsPage", "null tool row", pagedLists4478[2].args},
		{"ai-config", "resolveAiServiceConfigsPage", "null AI config row", pagedLists4478[3].args},
		{"ai-config endpoints", "resolveAiServiceConfigsPage", "null AI config row", append(append([]string{}, pagedLists4478[3].args...), "--with-endpoints")},
	}
	for _, tc := range cases {
		for _, mode := range [][]string{nil, {"--limit", "5"}} {
			t.Run(tc.name+strings.Join(mode, " "), func(t *testing.T) {
				srv, _ := pagedServer4478(t, func(string, map[string]any) string {
					return `{"data":{"` + tc.field + `":{"items":[null],"total":1,"hasMore":false}}}`
				})
				_, _, err := run4478(t, srv.URL, append(append([]string{}, tc.args...), mode...)...)
				if exitCodeFor(err) != 7 || err == nil || !strings.Contains(err.Error(), tc.msg) {
					t.Fatalf("want unavailable (7) naming a null row, got %v", err)
				}
			})
		}
	}
}

// The ai-config list has no provider, so its warning says "the list".
func TestAIConfigDropARepeatedRowWarnsWithoutAProvider4478(t *testing.T) {
	tc := pagedLists4478[3]
	srv, _ := pagedServer4478(t, func(_ string, vars map[string]any) string {
		if intVar4478(vars, "offset") == 0 {
			return pageOf4478(tc.field, tc.item, 0, 2, 3, true)
		}
		return pageOf4478(tc.field, tc.item, 1, 2, 3, false)
	})
	_, errText, err := run4478(t, srv.URL, tc.args...)
	if err != nil || !strings.Contains(errText, "warning: the list changed while reading; rows may be missing or repeated") {
		t.Fatalf("got %q (%v)", errText, err)
	}
}

func TestConversationHistoryRefusesANullMessage4478(t *testing.T) {
	srv, _ := pagedServer4478(t, func(string, map[string]any) string {
		return `{"data":{"chatHistoryPage":{"items":[null],"total":1,"hasMore":false}}}`
	})
	_, _, err := run4478(t, srv.URL, "conversation", "history", "chat1")
	if exitCodeFor(err) != 7 {
		t.Fatalf("want unavailable (7), got %v", err)
	}
}
