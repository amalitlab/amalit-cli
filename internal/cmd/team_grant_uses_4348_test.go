package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4348: `team grant uses <grant-id>`. The arm is picked by flag, never by
// falling back: no --app is the bound worker's own grant(ref:); --app is the
// manager's appGrants(appRef:) walk. Every pin is red on a main without it.

const (
	use4348Note    = `{"id":"u1","at":"2026-12-01T10:00:00Z","detail":"restart\tstaging\nonce\u001b[31m","detailBlankedAt":null,"detailBlankedByUserId":null,"runId":"r1","sessionId":"s1","workerId":"w1"}`
	use4348Blank   = `{"id":"u2","at":"2026-12-01T09:00:00Z","detail":null,"detailBlankedAt":"2026-12-02T08:00:00Z","detailBlankedByUserId":"usr-9","runId":null,"sessionId":"s1","workerId":"w1"}`
	use4348NoNote  = `{"id":"u3","at":"2026-12-01T08:00:00Z","detail":null,"detailBlankedAt":null,"detailBlankedByUserId":null,"runId":null,"sessionId":null,"workerId":"w1"}`
	uses4348Worker = `{"data":{"grant":{"id":"g1","useCount":3,"uses":{"total":3,"items":[` + use4348Note + `,` + use4348Blank + `,` + use4348NoNote + `]}}}}`
	uses4348Mgr    = `{"data":{"appGrants":{"total":4,"items":[{"id":"g1","useCount":3,"uses":{"total":3,"items":[` + use4348Note + `,` + use4348Blank + `,` + use4348NoNote + `]}}]}}}`
	ids4348        = `{"data":{"appGrants":{"total":4,"items":[{"id":"gA"},{"id":"gB"},{"id":"g1"},{"id":"gD"}]}}}`
)

func opCalls4348(calls *[]attnCall, op string) []attnCall {
	var out []attnCall
	for _, c := range *calls {
		if c.Op == op {
			out = append(out, c)
		}
	}
	return out
}

func TestGrantUsesWorkerArm4348(t *testing.T) {
	calls, out, err := runTeamTask(t, map[string]string{"TeamGrantUses": uses4348Worker}, "team", "grant", "uses", "g1", "--limit", "5", "--offset", "2")
	if err != nil {
		t.Fatal(err)
	}
	got := opCalls4348(calls, "TeamGrantUses")
	if len(got) != 1 || got[0].Session != "s-new" || got[0].Vars["ref"] != "g1" || got[0].Vars["limit"] != float64(5) || got[0].Vars["offset"] != float64(2) {
		t.Fatalf("the worker arm reads grant(ref:) as the bound session, paging the uses: %+v", *calls)
	}
	if len(opCalls4348(calls, "TeamAppGrantIds"))+len(opCalls4348(calls, "TeamAppGrantUses")) != 0 {
		t.Fatal("the worker arm must not touch appGrants")
	}
	// Three note states, apart.
	for _, want := range []string{"restart", "blanked 2026-12-02T08:00:00Z", "recorded without a note", "total: 3", "returned: 3", "offset: 2", "limit: 5", "page the uses", "useCount: 3"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// SafeCell turns tabs, line breaks and terminal codes into single spaces.
	if !strings.Contains(out, "restart staging once") || strings.Contains(out, "\x1b") || strings.Contains(out, "staging\nonce") {
		t.Errorf("a note must pass the safe-cell path:\n%q", out)
	}
	if strings.Contains(out, "usr-9") || strings.Contains(out, "unknown") || strings.Contains(out, "nobody") {
		t.Errorf("the worker arm never shows who blanked a note, nor unknown/nobody:\n%s", out)
	}
}

func TestGrantUsesManagerArmFindsTheRowThenReadsItsUses4348(t *testing.T) {
	calls, out, _, err := runManage1846(t, map[string]string{"TeamAppGrantIds": ids4348, "TeamAppGrantUses": uses4348Mgr}, "team", "grant", "uses", "g1", "--app", "acme.com:eng")
	if err != nil {
		t.Fatal(err)
	}
	ids := opCalls4348(calls, "TeamAppGrantIds")
	if len(ids) == 0 || ids[0].Vars["appRef"] != "acme.com:eng" || strings.Contains(ids[0].Query, "uses") {
		t.Fatalf("the walk must not select uses: %+v", ids)
	}
	re := opCalls4348(calls, "TeamAppGrantUses")
	if len(re) != 1 || re[0].Vars["offset"] != float64(2) || re[0].Session != "" || re[0].Vars["usesLimit"] != float64(20) || re[0].Vars["usesOffset"] != float64(0) {
		t.Fatalf("one re-read of the matching row (offset 2), as the person, selecting its uses: %+v", re)
	}
	for _, want := range []string{"blanked 2026-12-02T08:00:00Z by usr-9", "recorded without a note", "total: 3"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestGrantUsesManagerNoMatchIsNotFound4348(t *testing.T) {
	_, out, _, err := runManage1846(t, map[string]string{"TeamAppGrantIds": ids4348}, "team", "grant", "uses", "nope", "--app", "acme.com:eng")
	if exitCodeFor(err) != exitcode.NotFound || out != "" {
		t.Fatalf("an id the App does not list is exit 4, got %v %q", err, out)
	}
}

func TestGrantUsesManagerRowMovedIsNotFound4348(t *testing.T) {
	// The re-read answers a different row (the list shifted between the reads).
	other := strings.Replace(uses4348Mgr, `"id":"g1","useCount"`, `"id":"gZ","useCount"`, 1)
	_, _, _, err := runManage1846(t, map[string]string{"TeamAppGrantIds": ids4348, "TeamAppGrantUses": other}, "team", "grant", "uses", "g1", "--app", "acme.com:eng")
	if exitCodeFor(err) != exitcode.NotFound {
		t.Fatalf("a re-read that is not the matched row must not print another grant's uses: %v", err)
	}
}

func TestGrantUsesWorkerNullIsNotFoundAndNoFallback4348(t *testing.T) {
	calls, out, err := runTeamTask(t, map[string]string{"TeamGrantUses": `{"data":{"grant":null}}`, "TeamAppGrantIds": ids4348}, "team", "grant", "uses", "g1")
	if exitCodeFor(err) != exitcode.NotFound || out != "" {
		t.Fatalf("exit 4, got %v %q", err, out)
	}
	if len(opCalls4348(calls, "TeamAppGrantIds")) != 0 {
		t.Fatal("never fall back from an empty worker read to the manager arm")
	}
}

func TestGrantUsesEmptyPageIsNotNoUses4348(t *testing.T) {
	empty := `{"data":{"grant":{"id":"g1","useCount":0,"uses":{"total":0,"items":[]}}}}`
	_, out, err := runTeamTask(t, map[string]string{"TeamGrantUses": empty}, "team", "grant", "uses", "g1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "may not be allowed to read") || !strings.Contains(out, "has none") {
		t.Errorf("an empty page says both readings are possible:\n%s", out)
	}
	_, jout, err := runTeamTask(t, map[string]string{"TeamGrantUses": empty}, "team", "grant", "uses", "g1", "--json")
	if err != nil || !strings.Contains(jout, `"items": []`) && !strings.Contains(jout, `"items":[]`) {
		t.Fatalf("items is [] when empty: %v %s", err, jout)
	}
}

func TestGrantUsesJSONShapeAndLimitZero4348(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{"TeamGrantUses": uses4348Worker}, "team", "grant", "uses", "g1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var dto struct {
		Total int              `json:"total"`
		Items []map[string]any `json:"items"`
	}
	if e := json.Unmarshal([]byte(out), &dto); e != nil || dto.Total != 3 || len(dto.Items) != 3 {
		t.Fatalf("%v %s", e, out)
	}
	for _, k := range []string{"id", "at", "detail", "detailBlankedAt", "detailBlankedByUserId", "runId", "sessionId", "workerId"} {
		if _, ok := dto.Items[1][k]; !ok {
			t.Errorf("--json lacks %q (nulls are kept): %v", k, dto.Items[1])
		}
	}
	if dto.Items[1]["detail"] != nil || dto.Items[1]["detailBlankedAt"] == nil {
		t.Errorf("--json keeps the server's nulls: %v", dto.Items[1])
	}
	calls, out, err := runTeamTask(t, map[string]string{"TeamGrantUses": `{"data":{"grant":{"id":"g1","useCount":3,"uses":{"total":3,"items":[]}}}}`}, "team", "grant", "uses", "g1", "--limit", "0")
	if err != nil || !strings.Contains(out, "total: 3") || strings.Contains(out, "may not be allowed") {
		t.Fatalf("--limit 0 prints only the total, and an empty page of it is not a refusal reading: %v\n%s", err, out)
	}
	if g := opCalls4348(calls, "TeamGrantUses"); len(g) != 1 || g[0].Vars["limit"] != float64(0) {
		t.Fatalf("limit 0 is sent as 0: %+v", g)
	}
}

func TestGrantUsesReturnedBesideTotalWhenServerLowersTheLimit4348(t *testing.T) {
	more := strings.Replace(uses4348Worker, `"uses":{"total":3`, `"uses":{"total":9`, 1)
	_, out, err := runTeamTask(t, map[string]string{"TeamGrantUses": more}, "team", "grant", "uses", "g1", "--limit", "500")
	if err != nil || !strings.Contains(out, "total: 9; returned: 3") || !strings.Contains(out, "limit: 500") || !strings.Contains(out, "200") {
		t.Fatalf("print returned beside total and say the server caps at 200: %v\n%s", err, out)
	}
}

func TestGrantUsesBoundsAndHelp4348(t *testing.T) {
	for _, args := range [][]string{{"--limit", "-1"}, {"--offset", "-1"}} {
		calls, _, err := runTeamTask(t, map[string]string{"TeamGrantUses": uses4348Worker}, append([]string{"team", "grant", "uses", "g1"}, args...)...)
		if exitCodeFor(err) != exitcode.Usage || len(opCalls4348(calls, "TeamGrantUses")) != 0 {
			t.Errorf("%v: exit 2 before anything is sent, got %v", args, err)
		}
	}
	_, out, err := runTeamTask(t, nil, "team", "grant", "uses", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"blank-use-note", "--app", "newest first"} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q", want)
		}
	}
	if strings.Contains(out, "from the portal") {
		t.Error("the portal is not a source for the event id")
	}
}

func TestGrantUsesNullItemsAndEdges4348(t *testing.T) {
	// A null item is skipped, not dereferenced (worker and manager arm).
	withNull := strings.Replace(uses4348Worker, `"items":[`, `"items":[null,`, 1)
	_, out, err := runTeamTask(t, map[string]string{"TeamGrantUses": withNull}, "team", "grant", "uses", "g1")
	if err != nil || !strings.Contains(out, "returned: 3") {
		t.Fatalf("worker arm with a null item: %v\n%s", err, out)
	}
	mgrNull := strings.Replace(uses4348Mgr, `"items":[{"id":"g1","useCount":3,"uses":{"total":3,"items":[`, `"items":[{"id":"g1","useCount":3,"uses":{"total":3,"items":[null,`, 1)
	_, out, _, err = runManage1846(t, map[string]string{"TeamAppGrantIds": ids4348, "TeamAppGrantUses": mgrNull}, "team", "grant", "uses", "g1", "--app", "acme.com:eng")
	if err != nil || !strings.Contains(out, "returned: 3") {
		t.Fatalf("manager arm with a null item: %v\n%s", err, out)
	}
	// The server counts uses but the page holds none, below the total: an error, not a refusal reading.
	_, _, err = runTeamTask(t, map[string]string{"TeamGrantUses": `{"data":{"grant":{"id":"g1","useCount":2,"uses":{"total":2,"items":[]}}}}`}, "team", "grant", "uses", "g1")
	if exitCodeFor(err) != exitcode.Error {
		t.Fatalf("an inconsistent page is exit 1: %v", err)
	}
	// An offset past the end says so.
	_, out, err = runTeamTask(t, map[string]string{"TeamGrantUses": `{"data":{"grant":{"id":"g1","useCount":2,"uses":{"total":2,"items":[]}}}}`}, "team", "grant", "uses", "g1", "--offset", "5")
	if err != nil || !strings.Contains(out, "past the end of 2 uses") {
		t.Fatalf("past the end: %v\n%s", err, out)
	}
	// An empty --app is refused before anything is sent.
	calls, _, _, err := runManage1846(t, map[string]string{"TeamAppGrantIds": ids4348}, "team", "grant", "uses", "g1", "--app", "")
	if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
		t.Fatalf("--app \"\": exit 2 and nothing sent, got %v", err)
	}
	// A server refusal keeps its exit code.
	_, _, err = runTeamTask(t, map[string]string{"TeamGrantUses": `{"errors":[{"message":"no","extensions":{"code":"UNAUTHENTICATED"}}],"data":null}`}, "team", "grant", "uses", "g1")
	if err == nil || exitCodeFor(err) == exitcode.NotFound {
		t.Fatalf("a refusal is not a not-found: %v", err)
	}
}

func TestGrantUsesManagerWalkPagesTheIds4348(t *testing.T) {
	var ids []string
	for i := 0; i < 200; i++ {
		ids = append(ids, `{"id":"x`+strings.Repeat("0", 1)+string(rune('a'+i%26))+`"}`)
	}
	page1 := `{"data":{"appGrants":{"total":201,"items":[` + strings.Join(ids, ",") + `]}}}`
	page2 := `{"data":{"appGrants":{"total":201,"items":[{"id":"g1"}]}}}`
	responses := map[string]string{"TeamAppGrantIds": page1, "TeamAppGrantUses": uses4348Mgr}
	n := 0
	srv, calls := attnServerHook(t, responses, func(op string) {
		if op == "TeamAppGrantIds" {
			if n++; n == 2 {
				setAttnResponse(responses, "TeamAppGrantIds", page2)
			}
		}
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "team", "grant", "uses", "g1", "--app", "acme.com:eng"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	walk := opCalls4348(calls, "TeamAppGrantIds")
	re := opCalls4348(calls, "TeamAppGrantUses")
	if len(walk) != 2 || walk[1].Vars["offset"] != float64(200) || len(re) != 1 || re[0].Vars["offset"] != float64(200) {
		t.Fatalf("the walk pages by the rows it received and re-reads the row at offset 200: %+v %+v", walk, re)
	}
	_ = out
}

func TestGrantUsesNullUsesIsAnEmptyPage4348(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{"TeamGrantUses": `{"data":{"grant":{"id":"g1","useCount":0,"uses":null}}}`}, "team", "grant", "uses", "g1", "--json")
	if err != nil || !strings.Contains(out, `"total": 0`) {
		t.Fatalf("worker arm, uses:null: %v\n%s", err, out)
	}
	mgr := `{"data":{"appGrants":{"total":4,"items":[{"id":"g1","useCount":0,"uses":null}]}}}`
	_, out, _, err = runManage1846(t, map[string]string{"TeamAppGrantIds": ids4348, "TeamAppGrantUses": mgr}, "team", "grant", "uses", "g1", "--app", "acme.com:eng")
	if err != nil || !strings.Contains(out, "total: 0") {
		t.Fatalf("manager arm, uses:null: %v\n%s", err, out)
	}
}
