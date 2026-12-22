package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4349: the person-holder arm of `team grant uses`, through myGrants
// (cor:acl:140:05). It is picked by its own flag, --mine, and is never a
// fallback from an empty worker or manager read. myGrants has no read by id, so
// the arm walks the person's list (ids only) and re-reads the matched row.

const (
	mineIds4349  = `{"data":{"myGrants":{"total":4,"items":[{"id":"gA"},{"id":"gB"},{"id":"g1"},{"id":"gD"}]}}}`
	mineUses4349 = `{"data":{"myGrants":{"total":4,"items":[{"id":"g1","useCount":3,"uses":{"total":3,"items":[` + use4348Note + `,` + use4348Blank + `,` + use4348NoNote + `]}}]}}}`
)

func TestGrantUsesMineReadsTheHoldersOwnGrant4349(t *testing.T) {
	// runTeamTask binds a worker session (the worker arm's pin reads "s-new" off it), so
	// an empty Session on these calls proves the person arm does not carry the binding.
	calls, out, err := runTeamTask(t, map[string]string{"MyGrantIds": mineIds4349, "MyGrantUses": mineUses4349}, "team", "grant", "uses", "g1", "--mine", "--limit", "5", "--offset", "1")
	if err != nil {
		t.Fatal(err)
	}
	ids := opCalls4348(calls, "MyGrantIds")
	if len(ids) == 0 || strings.Contains(ids[0].Query, "uses") || ids[0].Session != "" {
		t.Fatalf("the walk selects ids only, as the person (no worker session): %+v", ids)
	}
	re := opCalls4348(calls, "MyGrantUses")
	if len(re) != 1 || re[0].Vars["offset"] != float64(2) || re[0].Vars["usesLimit"] != float64(5) || re[0].Vars["usesOffset"] != float64(1) || re[0].Session != "" {
		t.Fatalf("one re-read of the matched row (offset 2), paging the uses: %+v", re)
	}
	if n := len(opCalls4348(calls, "TeamGrantUses")) + len(opCalls4348(calls, "TeamAppGrantIds")); n != 0 {
		t.Fatal("the person arm touches neither grant(ref:) nor appGrants")
	}
	for _, want := range []string{"restart staging once", "blanked 2026-12-02T08:00:00Z", "recorded without a note", "total: 3", "returned: 3", "offset: 1", "limit: 5", "useCount: 3"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// A holder never reads who blanked a note.
	if strings.Contains(out, "usr-9") || strings.Contains(out, "\x1b") {
		t.Errorf("the holder arm never shows who blanked a note, and a note passes SafeCell:\n%q", out)
	}
}

func TestGrantUsesMineUnheldIdIsNotFoundAndNoFallback4349(t *testing.T) {
	calls, out, _, err := runManage1846(t, map[string]string{"MyGrantIds": mineIds4349, "TeamGrantUses": uses4348Worker, "TeamAppGrantIds": ids4348}, "team", "grant", "uses", "nope", "--mine")
	if exitCodeFor(err) != exitcode.NotFound || out != "" {
		t.Fatalf("an id the person does not hold is exit 4, got %v %q", err, out)
	}
	if strings.Contains(err.Error(), "nope") {
		t.Errorf("the id given is not echoed: %v", err)
	}
	if len(opCalls4348(calls, "TeamGrantUses"))+len(opCalls4348(calls, "TeamAppGrantIds")) != 0 {
		t.Fatal("never fall back from an empty person read to the worker or manager arm")
	}
}

func TestGrantUsesMineRefusesAppAndStaysOptIn4349(t *testing.T) {
	calls, _, _, err := runManage1846(t, map[string]string{"MyGrantIds": mineIds4349}, "team", "grant", "uses", "g1", "--mine", "--app", "acme.com:eng")
	if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
		t.Fatalf("--mine with --app is exit 2 and nothing is sent: %v", err)
	}
	// Without --mine the worker arm is still the default, and it does carry the binding.
	calls, _, err = runTeamTask(t, map[string]string{"TeamGrantUses": uses4348Worker}, "team", "grant", "uses", "g1")
	if err != nil || len(opCalls4348(calls, "MyGrantIds")) != 0 {
		t.Fatalf("the person arm runs only on --mine: %v", err)
	}
	if w := opCalls4348(calls, "TeamGrantUses"); len(w) != 1 || w[0].Session != "s-new" {
		t.Fatalf("control: the harness binds a worker session and the worker arm sends it: %+v", w)
	}
	// An empty --app beside --mine is still two arms.
	calls2, _, _, err := runManage1846(t, map[string]string{"MyGrantIds": mineIds4349}, "team", "grant", "uses", "g1", "--mine", "--app", "")
	if exitCodeFor(err) != exitcode.Usage || len(*calls2) != 0 {
		t.Fatalf("--mine with an empty --app is exit 2 and nothing is sent: %v", err)
	}
}

func TestGrantUsesMineRowMovedAndWalkPages4349(t *testing.T) {
	other := strings.Replace(mineUses4349, `"id":"g1","useCount"`, `"id":"gZ","useCount"`, 1)
	_, _, _, err := runManage1846(t, map[string]string{"MyGrantIds": mineIds4349, "MyGrantUses": other}, "team", "grant", "uses", "g1", "--mine")
	if exitCodeFor(err) != exitcode.NotFound {
		t.Fatalf("a re-read that is not the matched row must not print another grant's uses: %v", err)
	}
	var ids []string
	for i := 0; i < 200; i++ {
		ids = append(ids, `{"id":"x`+string(rune('a'+i%26))+`"}`)
	}
	page1 := `{"data":{"myGrants":{"total":201,"items":[` + strings.Join(ids, ",") + `]}}}`
	page2 := `{"data":{"myGrants":{"total":201,"items":[{"id":"g1"}]}}}`
	responses := map[string]string{"MyGrantIds": page1, "MyGrantUses": mineUses4349}
	n := 0
	srv, calls := attnServerHook(t, responses, func(op string) {
		if op == "MyGrantIds" {
			if n++; n == 2 {
				setAttnResponse(responses, "MyGrantIds", page2)
			}
		}
	})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "team", "grant", "uses", "g1", "--mine"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	walk, re := opCalls4348(calls, "MyGrantIds"), opCalls4348(calls, "MyGrantUses")
	if len(walk) != 2 || walk[1].Vars["offset"] != float64(200) || len(re) != 1 || re[0].Vars["offset"] != float64(200) {
		t.Fatalf("the walk pages by the rows it received and re-reads the row at offset 200: %+v %+v", walk, re)
	}
}

func TestGrantUsesMineEmptyPageAndNullUses4349(t *testing.T) {
	empty := `{"data":{"myGrants":{"total":4,"items":[{"id":"g1","useCount":0,"uses":null}]}}}`
	_, out, _, err := runManage1846(t, map[string]string{"MyGrantIds": mineIds4349, "MyGrantUses": empty}, "team", "grant", "uses", "g1", "--mine", "--json")
	if err != nil || !strings.Contains(out, `"total": 0`) || !strings.Contains(out, `"items": []`) {
		t.Fatalf("uses:null is an empty page, items []: %v\n%s", err, out)
	}
	_, out, _, err = runManage1846(t, map[string]string{"MyGrantIds": mineIds4349, "MyGrantUses": empty}, "team", "grant", "uses", "g1", "--mine")
	if err != nil || !strings.Contains(out, "may not be allowed to read") {
		t.Fatalf("an empty page says both readings are possible: %v\n%s", err, out)
	}
}

func TestGrantUsesMineHelp4349(t *testing.T) {
	_, out, err := runTeamTask(t, nil, "team", "grant", "uses", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--mine", "holder read its own grants", "amalit auth grants"} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q", want)
		}
	}
	// The help-citations ratchet (cli#2525) bars a new citation in help, so the clause
	// is named in the code and the PR, not in the page.
	if strings.Contains(out, "cor:acl:140:05") {
		t.Error("help carries no new citation")
	}
	if strings.Contains(out, "(not this command yet)") {
		t.Error("the stale 'not this command yet' sentence must go")
	}
}

func TestGrantUsesMineServerFailuresAreNotNotFound4349(t *testing.T) {
	_, _, _, err := runManage1846(t, map[string]string{"MyGrantIds": `{"data":{"myGrants":null}}`}, "team", "grant", "uses", "g1", "--mine")
	if exitCodeFor(err) != exitcode.Error {
		t.Fatalf("no page is exit 1, not a not-found: %v", err)
	}
	_, _, _, err = runManage1846(t, map[string]string{"MyGrantIds": `{"errors":[{"message":"no","extensions":{"code":"UNAUTHENTICATED"}}],"data":null}`}, "team", "grant", "uses", "g1", "--mine")
	if err == nil || exitCodeFor(err) == exitcode.NotFound {
		t.Fatalf("a server refusal keeps its code and is not a not-found: %v", err)
	}
}
