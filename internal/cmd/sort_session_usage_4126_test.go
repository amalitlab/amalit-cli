package cmd

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4126 slice 2: --sort on `team session list` and `usage events`.

func sort4126Run(t *testing.T, respond func(op string) string, args ...string) (out, stderr string, code int, calls map[string]json.RawMessage, ops []string) {
	t.Helper()
	var mu sync.Mutex
	srv, calls := captureGraphQLFunc(t, func(op string) string {
		mu.Lock()
		ops = append(ops, op)
		mu.Unlock()
		return respond(op)
	})
	f, o := testFactory(t)
	e := &strings.Builder{}
	f.IOStreams.ErrOut = e
	root := NewRootCmd(f)
	root.SetArgs(append(args, "--server", srv.URL))
	err := root.Execute()
	if err != nil {
		code = renderError(f, err)
	}
	return o.String(), e.String(), code, calls, ops
}

func sort4126Vars(t *testing.T, calls map[string]json.RawMessage, op string) map[string]any {
	t.Helper()
	raw, ok := calls[op]
	if !ok {
		t.Fatalf("%s was not sent; sent %v", op, keys4126(calls))
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func keys4126(m map[string]json.RawMessage) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	return k
}

const (
	sessions4126Empty = `{"data":{"sessionsPage":{"total":0,"hasMore":false,"items":[]}}}`
	usage4126Empty    = `{"data":{"usageEventsPage":{"total":0,"hasMore":false,"items":[]}}}`
)

func TestSessionListSortWire4126(t *testing.T) {
	_, stderr, code, calls, _ := sort4126Run(t, func(string) string { return sessions4126Empty },
		"team", "session", "list", "--sort", "turnCount:desc,type", "--sort", "startedAt:asc", "--customer", "c-1", "--repo", "acme/w", "--limit", "5", "--json")
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	v := sort4126Vars(t, calls, "TeamSessionsPageSorted")
	want := []any{
		map[string]any{"field": "turnCount", "direction": "desc"},
		map[string]any{"field": "type"}, // no direction: omitted, never null
		map[string]any{"field": "startedAt", "direction": "asc"},
	}
	if got, _ := json.Marshal(v["sort"]); string(got) != mustJSON4126(want) {
		t.Errorf("sort = %s, want %s", got, mustJSON4126(want))
	}
	if v["customerId"] != "c-1" || v["repo"] != "acme/w" || v["limit"] != float64(5) {
		t.Errorf("filters must ride with the sort: %#v", v)
	}
}

func mustJSON4126(v any) string { b, _ := json.Marshal(v); return string(b) }

// No flag, no sort: the plain documents are sent, unchanged, and carry no sort.
func TestSessionListNoSortSendsPlainDocument4126(t *testing.T) {
	_, stderr, code, calls, ops := sort4126Run(t, func(string) string { return sessions4126Empty }, "team", "session", "list", "--json")
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	for _, op := range ops {
		if strings.Contains(op, "Sorted") {
			t.Errorf("no --sort must not send %s", op)
		}
	}
	if _, has := sort4126Vars(t, calls, "TeamSessionsPage")["sort"]; has {
		t.Error("sort present without the flag")
	}
}

// A key the generated enum does not define, a bad direction and an empty key are
// usage errors with nothing sent; the message names the enum's keys.
func TestSessionListSortRefusedBeforeAnyCall4126(t *testing.T) {
	for _, arg := range []string{"worker", "summary", "startedat", "startedAt:up", "startedAt:", ",type", "type,", ":asc"} {
		_, stderr, code, _, ops := sort4126Run(t, func(string) string { return sessions4126Empty }, "team", "session", "list", "--sort", arg)
		if code != exitcode.Usage || len(ops) != 0 {
			t.Errorf("--sort %q: code %d, calls %v, stderr %s", arg, code, ops, stderr)
		}
		if arg == "worker" {
			var fields []string
			for _, f := range gen.AllSessionSortField {
				fields = append(fields, string(f))
			}
			if len(fields) == 0 {
				t.Fatal("gen.AllSessionSortField is empty")
			}
			if want := strings.Join(fields, ", "); !strings.Contains(stderr, want) {
				t.Errorf("the refusal must list the generated enum %q: %s", want, stderr)
			}
		}
	}
	_, stderr, code, _, ops := sort4126Run(t, func(string) string { return sessions4126Empty }, "team", "session", "list", "--pr", "acme/w#1", "--sort", "type")
	if code != exitcode.Usage || len(ops) != 0 {
		t.Errorf("--pr with --sort: code %d, calls %v", code, ops)
	}
	// The refusal names the flag and the provenance query it cannot join.
	if !strings.Contains(stderr, "--sort") || !strings.Contains(stderr, "worklog provenance query") {
		t.Errorf("the refusal must name --sort and the provenance query: %s", stderr)
	}
}

// An older server does not know the sort argument: its validation error is
// shown as it came and nothing is retried without the sort (the doc promises
// "an older server refuses the argument").
func TestSessionListAndUsageSortOlderServerRefuses4190(t *testing.T) {
	refusal := `{"errors":[{"message":"Unknown argument \"sort\" on field \"Query.sessionsPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	for _, c := range [][]string{
		{"team", "session", "list", "--sort", "type"},
		{"usage", "events", "--sort", "type"},
	} {
		_, stderr, code, _, ops := sort4126Run(t, func(string) string { return refusal }, c...)
		if code != exitcode.Usage || !strings.Contains(stderr, `Unknown argument "sort"`) {
			t.Errorf("%v: code %d, stderr %s", c, code, stderr)
		}
		if len(ops) != 1 || !strings.Contains(ops[0], "Sorted") {
			t.Errorf("%v: want exactly one sorted request, none retried unsorted: %v", c, ops)
		}
	}
}

// --active with --sort combines: the sort rides the wire on every page and the
// client-side ended filter keeps the server's order (here oldest first, which a
// client-side newest-first re-sort would reverse).
func TestSessionListActiveWithSort4190(t *testing.T) {
	ended := strings.Replace(session4126("s-ended", "2026-07-01T00:00:00Z"), `"endedAt":null`, `"endedAt":"2026-08-04T00:00:00Z"`, 1)
	older, newer := session4126("s-b", "2026-08-01T00:00:00Z"), session4126("s-a", "2026-08-02T00:00:00Z")
	var n int
	var mu sync.Mutex
	var ops []string
	var pages []json.RawMessage // the variables of each request, in order: `calls` keeps only the last per operation
	var calls map[string]json.RawMessage
	srv, calls := captureGraphQLFunc(t, func(op string) string {
		mu.Lock()
		defer mu.Unlock()
		capturedMu.Lock()
		pages = append(pages, calls[op])
		capturedMu.Unlock()
		ops = append(ops, op)
		n++
		if n == 1 {
			return `{"data":{"sessionsPage":{"total":3,"hasMore":true,"items":[` + ended + `,` + older + `]}}}`
		}
		return `{"data":{"sessionsPage":{"total":3,"hasMore":false,"items":[` + newer + `]}}}`
	})
	f, o := testFactory(t)
	e := &strings.Builder{}
	f.IOStreams.ErrOut = e
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "list", "--active", "--sort", "startedAt:asc", "--json", "--server", srv.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("%d %s", renderError(f, err), e.String())
	}
	out := o.String()
	if len(ops) != 2 || ops[0] != "TeamSessionsPageSorted" || ops[1] != "TeamSessionsPageSorted" {
		t.Errorf("both pages must be sorted requests: %v", ops)
	}
	// "The whole result is sorted, then paged" (cor:api:120:02): every page carries the same sort, value and all.
	for i, raw := range pages {
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		if got := mustJSON4126(v["sort"]); got != `[{"direction":"asc","field":"startedAt"}]` {
			t.Errorf("sort on page %d = %s", i+1, got)
		}
	}
	if len(pages) != 2 {
		t.Errorf("recorded %d page requests, want 2", len(pages))
	}
	var rows []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != "s-b" || rows[1].ID != "s-a" {
		t.Errorf("active rows in the server's (oldest first) order: %s", out)
	}
}

// The server's refusal of a repeated field is shown, not swallowed.
func TestSessionListSortServerRefusalShown4126(t *testing.T) {
	_, stderr, code, _, _ := sort4126Run(t, func(string) string {
		return `{"errors":[{"message":"sort names type twice","extensions":{"code":"BAD_USER_INPUT"}}],"data":null}`
	}, "team", "session", "list", "--sort", "type,type:desc")
	if code == 0 || !strings.Contains(stderr, "sort names type twice") {
		t.Errorf("code %d, stderr %s", code, stderr)
	}
}

func session4126(id, startedAt string) string {
	return `{"id":"` + id + `","agentId":"agt1","workerId":"wkr1","worker":{"id":"wkr1","name":"Iris","role":"backend-engineer"},"userId":"u1","type":"DEVELOPER","repo":"acme/w","branch":null,"prNumber":null,"startedAt":"` + startedAt + `","endedAt":null,"host":"h","tool":"t","transcriptPath":null,"llmModel":null}`
}

// With --sort the rows keep the server's order even when a concurrent insert
// forced the scan to restart (which re-sorts newest first without --sort).
func TestSessionListSortKeepsServerOrderAfterRestart4126(t *testing.T) {
	older, newer := session4126("s-a", "2026-08-01T00:00:00Z"), session4126("s-b", "2026-08-02T00:00:00Z")
	run := func(served string, args ...string) []string {
		var n int
		var mu sync.Mutex
		out, stderr, code, _, _ := sort4126Run(t, func(string) string {
			mu.Lock()
			defer mu.Unlock()
			n++
			switch n {
			case 1: // pass one: one of the two rows, more claimed
				return `{"data":{"sessionsPage":{"total":2,"hasMore":true,"items":[` + older + `]}}}`
			case 2: // nothing new while the total is unmet: restart
				return `{"data":{"sessionsPage":{"total":2,"hasMore":false,"items":[]}}}`
			default: // the restarted pass, in the order the server was asked for
				return `{"data":{"sessionsPage":{"total":2,"hasMore":false,"items":[` + served + `]}}}`
			}
		}, append([]string{"team", "session", "list", "--json"}, args...)...)
		if code != 0 {
			t.Fatalf("%d %s", code, stderr)
		}
		var rows []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		return ids
	}
	// Under --sort the server's order IS the requested order, served here OLDEST first: a client re-sort newest first
	// (the no-sort recovery) would turn it into s-b,s-a, which the old newest-first fake could not tell from the server's.
	if got := strings.Join(run(older+","+newer, "--sort", "startedAt:asc"), ","); got != "s-a,s-b" {
		t.Errorf("--sort startedAt:asc: %s, want the server's order s-a,s-b", got)
	}
	// Descending, the server's order is newest first, which the no-sort recovery would also give; the row pins that
	// --sort startedAt:desc keeps the served order (it cannot tell the two apart, the asc row above does).
	if got := strings.Join(run(newer+","+older, "--sort", "startedAt:desc"), ","); got != "s-b,s-a" {
		t.Errorf("--sort startedAt:desc: %s, want the server's order s-b,s-a", got)
	}
	if got := strings.Join(run(newer+","+older), ","); got != "s-b,s-a" {
		t.Errorf("no --sort keeps the newest-first recovery: %s", got)
	}
}

func TestUsageEventsSortWire4126(t *testing.T) {
	_, stderr, code, calls, _ := sort4126Run(t, func(string) string { return usage4126Empty },
		"usage", "events", "--sort", "type,createdAt:desc", "--app-key", "k1", "--memory", "acme.com:kb", "--json")
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	v := sort4126Vars(t, calls, "UsageEventsPageSorted")
	if got := mustJSON4126(v["sort"]); got != `[{"field":"type"},{"direction":"desc","field":"createdAt"}]` {
		t.Errorf("sort = %s", got)
	}
	if v["appKey"] != "k1" || v["memoryId"] != "ama:mem:acme.com:kb" {
		t.Errorf("filters must ride with the sort: %#v", v)
	}
	// App key absent: omitted, never null.
	_, _, _, calls, _ = sort4126Run(t, func(string) string { return usage4126Empty }, "usage", "events", "--sort", "model", "--json")
	if _, has := sort4126Vars(t, calls, "UsageEventsPageSorted")["appKey"]; has {
		t.Error("appKey must be omitted when not given")
	}
}

func TestUsageEventsNoSortSendsPlainDocument4126(t *testing.T) {
	_, stderr, code, calls, ops := sort4126Run(t, func(string) string { return usage4126Empty }, "usage", "events", "--json")
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	if len(ops) != 1 || ops[0] != "UsageEventsPage" {
		t.Errorf("ops = %v", ops)
	}
	if _, has := sort4126Vars(t, calls, "UsageEventsPage")["sort"]; has {
		t.Error("sort present without the flag")
	}
}

func TestUsageEventsSortRefusedBeforeAnyCall4126(t *testing.T) {
	for _, arg := range []string{"cost", "tokensIn", "type:sideways", "createdAt,,type"} {
		_, stderr, code, _, ops := sort4126Run(t, func(string) string { return usage4126Empty }, "usage", "events", "--sort", arg)
		if code != exitcode.Usage || len(ops) != 0 {
			t.Errorf("--sort %q: code %d, calls %v, stderr %s", arg, code, ops, stderr)
		}
		if arg == "cost" && !strings.Contains(stderr, "createdAt, model, type") {
			t.Errorf("the refusal must list the enum: %s", stderr)
		}
	}
}

// Rows keep the order the server sent: nothing re-sorts the page.
func TestUsageEventsSortKeepsServerOrder4126(t *testing.T) {
	ev := func(id, at string) string {
		return `{"id":"` + id + `","type":"read","createdAt":"` + at + `","memoryId":null,"nodeLoc":null,"provider":null,"model":"m","keyOwnerType":null,"tokensIn":null,"tokensOut":null,"costMicroCents":null,"correctedCostMicroCents":null}`
	}
	out, stderr, code, _, _ := sort4126Run(t, func(string) string {
		return `{"data":{"usageEventsPage":{"total":2,"hasMore":false,"items":[` + ev("e-old", "2026-01-01T00:00:00Z") + `,` + ev("e-new", "2026-02-01T00:00:00Z") + `]}}}`
	}, "usage", "events", "--sort", "createdAt:asc", "--json")
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	if strings.Index(out, "e-old") > strings.Index(out, "e-new") || !strings.Contains(out, "e-old") {
		t.Errorf("order changed: %s", out)
	}
}

func TestUsageEventsSortServerRefusalShown4126(t *testing.T) {
	_, stderr, code, _, _ := sort4126Run(t, func(string) string {
		return `{"errors":[{"message":"sort names type twice","extensions":{"code":"BAD_USER_INPUT"}}],"data":null}`
	}, "usage", "events", "--sort", "type,type")
	if code == 0 || !strings.Contains(stderr, "sort names type twice") {
		t.Errorf("code %d, stderr %s", code, stderr)
	}
}
