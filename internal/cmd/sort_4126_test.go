package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// cli#4126 slice 1 (hadron-server#603, cor:api:120:02 Sorting): `team task list --sort` and `asset list --sort`.

func sortCall4126(t *testing.T, calls *[]attnCall, op string) attnCall {
	t.Helper()
	var found []attnCall
	for _, c := range *calls {
		if c.Op == op {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly one %s call, got %d: %+v", op, len(found), *calls)
	}
	return found[0]
}

func TestTaskListSortSendsKeysInOrder4126(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListSorted"] = taskPage2734(taskFieldsJSON, 1, false)
	calls, _, err := runTeamTask(t, r, "team", "task", "list", "--sort", "status", "--sort", "createdAt:desc", "--sort", "title:asc", "--json")
	if err != nil {
		t.Fatal(err)
	}
	c := sortCall4126(t, calls, "AgentTaskListSorted")
	if got := asJSON(c.Vars["sort"]); got != `[{"field":"status"},{"field":"createdAt","direction":"desc"},{"field":"title","direction":"asc"}]` {
		// map key order is not fixed; compare structurally.
		var want, have []map[string]string
		_ = json.Unmarshal([]byte(`[{"field":"status"},{"field":"createdAt","direction":"desc"},{"field":"title","direction":"asc"}]`), &want)
		_ = json.Unmarshal([]byte(got), &have)
		if asJSON(want) != asJSON(have) {
			t.Fatalf("sort = %s", got)
		}
	}
	for _, op := range []string{"AgentTaskList", "AgentTaskListCursor"} {
		for _, call := range *calls {
			if call.Op == op {
				t.Errorf("a sorted list must not read through %s", op)
			}
		}
	}
	if strings.Contains(c.Query, "nextCursor") || strings.Contains(c.Query, "after:") {
		t.Errorf("the sorted document carries no cursor: %s", c.Query)
	}
}

func TestTaskListNoSortFlagSendsNoSort4126(t *testing.T) {
	r := taskResponses()
	r["AgentTaskList"] = taskPage2734(taskFieldsJSON, 1, false)
	calls, _, err := runTeamTask(t, r, "team", "task", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range *calls {
		if _, has := c.Vars["sort"]; has || strings.Contains(c.Query, "sort") {
			t.Errorf("no flag, no sort: %s %v", c.Op, c.Vars)
		}
		if c.Op == "AgentTaskListSorted" {
			t.Error("no flag, no sorted document")
		}
	}
}

func TestTaskListSortKeepsServerOrder4126(t *testing.T) {
	// The CLI never re-sorts a sorted page (cf. sortNewestFirst on session list): rows come out as served.
	r := taskResponses()
	r["AgentTaskListSorted"] = taskPage2734(taskWithID2734("zzz")+","+taskWithID2734("aaa")+","+taskWithID2734("mmm"), 3, false)
	_, out, err := runTeamTask(t, r, "team", "task", "list", "--sort", "title", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Tasks []struct {
			ID string `json:"id"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Tasks) != 3 || page.Tasks[0].ID != "zzz" || page.Tasks[1].ID != "aaa" || page.Tasks[2].ID != "mmm" {
		t.Fatalf("rows reordered: %s", out)
	}
}

func TestTaskListSortPagesByOffsetWithSameSort4126(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListSorted"] = taskPage2734(taskRows2734(2), 5, true)
	calls, out, err := runTeamTask(t, r, "team", "task", "list", "--sort", "title:desc", "--limit", "2", "--offset", "2", "--json")
	if err != nil {
		t.Fatal(err)
	}
	c := sortCall4126(t, calls, "AgentTaskListSorted")
	if c.Vars["offset"] != float64(2) || c.Vars["limit"] != float64(2) {
		t.Errorf("vars = %v", c.Vars)
	}
	if strings.Contains(out, "nextCursor") {
		t.Errorf("a sorted page carries no cursor key: %s", out)
	}
	// Text mode names the offset and the same --sort for the next page, never --after.
	r2 := runTeamTaskFactory(t, r, "team", "task", "list", "--sort", "title:desc", "--sort", "status", "--limit", "2", "--offset", "2")
	if r2.Err != nil {
		t.Fatal(r2.Err)
	}
	errOut := r2.Factory.IOStreams.ErrOut.(*strings.Builder).String()
	if !strings.Contains(errOut, "continue with --offset 4 --sort title:desc --sort status") || strings.Contains(errOut, "--after") {
		t.Errorf("continuation = %q", errOut)
	}
}

func TestTaskListSortRefusals4126(t *testing.T) {
	for _, argv := range [][]string{
		{"--sort", "priority"},                // not in AgentTaskSortField
		{"--sort", "CREATEDAT"},               // no case folding
		{"--sort", "title:up"},                // not a SortDirection
		{"--sort", ""},                        // empty
		{"--sort", "title", "--after", "abc"}, // the server refuses a cursor with a sort
		{"--sort", "title", "--team"},         // the team view reads the whole App
	} {
		r := taskResponses()
		calls, _, err := runTeamTask(t, r, append([]string{"team", "task", "list"}, argv...)...)
		if exitCodeFor(err) != 2 {
			t.Errorf("%v: want exit 2, got %v", argv, err)
		}
		for _, c := range *calls {
			if strings.HasPrefix(c.Op, "AgentTaskList") {
				t.Errorf("%v: nothing may be sent, saw %s", argv, c.Op)
			}
		}
	}
}

func TestTaskListSortServerRefusalIsShown4126(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListSorted"] = `{"errors":[{"message":"sort names the field status twice","extensions":{"code":"BAD_USER_INPUT"}}],"data":null}`
	_, _, err := runTeamTask(t, r, "team", "task", "list", "--sort", "status", "--sort", "status:desc")
	if exitCodeFor(err) != 2 || err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("a repeated field is the server's refusal, shown: %v", err)
	}
}

func TestTaskListSortOlderServerIsNamed4126(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListSorted"] = `{"errors":[{"message":"Unknown argument \"sort\" on field \"Query.agentTasksPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	_, _, err := runTeamTask(t, r, "team", "task", "list", "--sort", "title")
	if exitCodeFor(err) != 2 || err == nil || !strings.Contains(err.Error(), "does not take --sort") {
		t.Fatalf("an older server is named, exit 2: %v", err)
	}
}

func TestAssetListSort4126(t *testing.T) {
	row := assetJSON("a1", "one.png", "image/png", 10, "CLEAN", "null")
	memSorted := `{"data":{"memoryAssets":{"total":1,"hasMore":false,"assets":[` + row + `]}}}`
	allSorted := `{"data":{"assets":{"total":1,"items":[{"id":"a1","urn":"hrn:asset:acme.com:kb:assets:a1","filename":"f.png","mimeType":"image/png","sizeBytes":3,
		"description":null,"scanStatus":"CLEAN","scanSignature":null,"uploadedAt":"2026-10-31T00:00:00Z","uploadedBy":null,"deletedAt":null,"memoryId":"mem1",
		"publicUrl":null,"publicLinkEnabled":false,"canManagePublicLink":false,"publicLinkAvailable":false}]}}}`
	responses := map[string]string{"GetMemory": assetMemoryResp, "MemoryAssetsSorted": memSorted, "ListAssetsSorted": allSorted}
	for _, tc := range []struct {
		op   string
		args []string
	}{
		{"MemoryAssetsSorted", []string{"asset", "list", "-m", "acme.com::kb", "--sort", "sizeBytes:desc", "--sort", "filename", "--json"}},
		{"ListAssetsSorted", []string{"asset", "list", "--all", "--sort", "sizeBytes:desc", "--sort", "filename", "--json"}},
	} {
		captured, out, err := run1341(t, responses, tc.args...)
		if err != nil {
			t.Fatalf("%s: %v\n%s", tc.op, err, out)
		}
		v := vars1341(t, captured, tc.op)
		if asJSON(v["sort"]) != `[{"direction":"desc","field":"sizeBytes"},{"field":"filename"}]` {
			t.Errorf("%s: sort = %s", tc.op, asJSON(v["sort"]))
		}
		for _, plain := range []string{"MemoryAssets", "ListAssets"} {
			if _, sent := captured[plain]; sent {
				t.Errorf("%s: the unsorted document must not be sent", tc.op)
			}
		}
	}
}

func TestAssetListNoSortSendsNoSort4126(t *testing.T) {
	responses := map[string]string{"ListAssets": `{"data":{"assets":{"total":0,"items":[]}}}`}
	captured, out, err := run1341(t, responses, "asset", "list", "--all", "--json")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, has := vars1341(t, captured, "ListAssets")["sort"]; has {
		t.Error("no flag, no sort")
	}
	if _, sent := captured["ListAssetsSorted"]; sent {
		t.Error("no flag, no sorted document")
	}
}

func TestAssetListSortRefusals4126(t *testing.T) {
	responses := map[string]string{"GetMemory": assetMemoryResp}
	for _, args := range [][]string{
		{"asset", "list", "--all", "--sort", "description"},
		{"asset", "list", "--all", "--sort", "filename:sideways"},
		{"asset", "list", "-m", "acme.com::kb", "--sort", "uploadedat"},
	} {
		captured, _, err := run1341(t, responses, args...)
		refused1341(t, captured, err, strings.Join(args, " "), "ListAssetsSorted", "MemoryAssetsSorted", "ListAssets", "MemoryAssets")
	}
}

func TestAssetListSortOlderServerIsNamed4126(t *testing.T) {
	responses := map[string]string{"ListAssetsSorted": `{"errors":[{"message":"Unknown argument \"sort\" on field \"Query.assets\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`}
	_, _, err := run1341(t, responses, "asset", "list", "--all", "--sort", "filename")
	if exitCodeFor(err) != 2 || err == nil || !strings.Contains(err.Error(), "does not take --sort") {
		t.Fatalf("an older server is named, exit 2: %v", err)
	}
}

// Rules 3 and 4 on the asset paths: rows keep the server's order, and the next page advances the offset with the
// same sort.
func TestAssetListSortKeepsOrderAndPagesWithSameSort4126(t *testing.T) {
	rowOf := func(id, name string) string { return assetJSON(id, name, "image/png", 10, "CLEAN", "null") }
	allRow := func(id, name string) string {
		return `{"id":"` + id + `","urn":"hrn:asset:acme.com:kb:assets:` + id + `","filename":"` + name + `","mimeType":"image/png","sizeBytes":3,
		"description":null,"scanStatus":"CLEAN","scanSignature":null,"uploadedAt":"2026-10-31T00:00:00Z","uploadedBy":null,"deletedAt":null,"memoryId":"mem1",
		"publicUrl":null,"publicLinkEnabled":false,"canManagePublicLink":false,"publicLinkAvailable":false}`
	}
	for _, tc := range []struct {
		op   string
		args []string
		page func(call int) string
	}{
		{"MemoryAssetsSorted", []string{"asset", "list", "-m", "acme.com::kb", "--sort", "filename:desc", "--json"}, func(call int) string {
			if call == 1 {
				return assetListResp(3, true, rowOf("z", "z.png"), rowOf("a", "a.png"))
			}
			return assetListResp(3, false, rowOf("m", "m.png"))
		}},
		{"ListAssetsSorted", []string{"asset", "list", "--all", "--sort", "filename:desc", "--json"}, func(call int) string {
			if call == 1 {
				return `{"data":{"assets":{"total":3,"items":[` + allRow("z", "z.png") + `,` + allRow("a", "a.png") + `]}}}`
			}
			return `{"data":{"assets":{"total":3,"items":[` + allRow("m", "m.png") + `]}}}`
		}},
	} {
		call := 0
		gql, captured := captureGraphQLFunc(t, func(op string) string {
			switch op {
			case "GetMemory":
				return assetMemoryResp
			case tc.op:
				call++
				return tc.page(call)
			}
			return ""
		})
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs(append(tc.args, "--server", gql.URL))
		if err := root.Execute(); err != nil {
			t.Fatalf("%s: %v\n%s", tc.op, err, out.String())
		}
		var dto struct {
			Assets []struct {
				ID string `json:"id"`
			} `json:"assets"`
		}
		if err := json.Unmarshal([]byte(out.String()), &dto); err != nil {
			t.Fatal(err)
		}
		if len(dto.Assets) != 3 || dto.Assets[0].ID != "z" || dto.Assets[1].ID != "a" || dto.Assets[2].ID != "m" {
			t.Errorf("%s: rows must keep the server's order across pages: %s", tc.op, out.String())
		}
		if call != 2 {
			t.Errorf("%s: want 2 pages, got %d", tc.op, call)
		}
		// The captured variables are the LAST request's: the second page advanced by the rows served, same sort.
		v := vars1341(t, captured, tc.op)
		pos := v["offset"]
		if tc.op == "MemoryAssetsSorted" {
			pos = v["skip"]
		}
		if pos != float64(2) || asJSON(v["sort"]) != `[{"direction":"desc","field":"filename"}]` {
			t.Errorf("%s: second page vars = %v", tc.op, v)
		}
	}
}
