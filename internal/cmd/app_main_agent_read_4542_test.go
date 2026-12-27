package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// cli#4542: app get and app agent list show App.mainAgent (hadron-server#8875). The gate's four FIT conditions:
// (1) a null is "none, or not visible to you" in app get, and "none" in the list only when the roster is complete;
// (2) a list row is marked only when its id equals mainAgent.id; (3) the --json shapes are kept (a boolean per row,
// mainAgentId/Urn/Name in app get); (4) the help never says the main Agent decides capacity or self-join.

const (
	mainIs4542     = `{"data":{"app":{"id":"capp100000000000000000000","mainAgent":{"id":"agt10","urn":"ama:agent:acme.com:lead","name":"Lead Bot"}}}}`
	mainNull4542   = `{"data":{"app":{"id":"capp100000000000000000000","mainAgent":null}}}`
	mainOldServer  = `{"errors":[{"message":"Cannot query field \"mainAgent\" on type \"App\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	twoAgents4542  = `{"data":{"app":{"id":"capp100000000000000000000","urn":"ama:app:acme.com:support","name":"Support App","agents":[{"id":"agt9","urn":"ama:agent:acme.com:support-bot","name":"Support Bot","description":null,"visibility":"ORGANIZATION","organizationId":"o1","personaRole":null,"createdAt":"2026-08-11T00:00:00Z"},{"id":"agt10","urn":"ama:agent:acme.com:lead","name":"Lead Bot","description":null,"visibility":"ORGANIZATION","organizationId":"o1","personaRole":null,"createdAt":"2026-08-11T00:00:00Z"}],"appAgents":[{"agent":{"id":"agt9"},"bootPromptRef":null,"bootPromptTargetDeleted":null,"installMethod":null,"importer":null},{"agent":{"id":"agt10"},"bootPromptRef":null,"bootPromptTargetDeleted":null,"installMethod":null,"importer":null}]}}}`
	oneHiddenAgent = `{"data":{"app":{"id":"capp100000000000000000000","urn":"ama:app:acme.com:support","name":"Support App","agents":[{"id":"agt9","urn":"ama:agent:acme.com:support-bot","name":"Support Bot","description":null,"visibility":"ORGANIZATION","organizationId":"o1","personaRole":null,"createdAt":"2026-08-11T00:00:00Z"}],"appAgents":[{"agent":{"id":"agt9"},"bootPromptRef":null,"bootPromptTargetDeleted":null,"installMethod":null,"importer":null},{"agent":null,"bootPromptRef":null,"bootPromptTargetDeleted":null,"installMethod":null,"importer":null}]}}}`
)

func listRun4542(t *testing.T, roster, main string, args ...string) (string, error) {
	t.Helper()
	gql, _ := captureGraphQL(t, map[string]string{"AppAgentEffectiveRoster": roster, "GetAppMainAgent": main})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"app", "agent", "list", "hrn:app:acme.com:support"}, args...), "--server", gql.URL))
	err := root.Execute()
	return out.String(), err
}

func getRun4542(t *testing.T, main string, args ...string) (string, error) {
	t.Helper()
	gql, _ := captureGraphQL(t, map[string]string{
		"GetAppMetadata":  `{"data":{"app":{"id":"capp100000000000000000000","urn":"ama:app:acme.com:support","name":"Support App","appType":"WORKSTATION","description":null}}}`,
		"GetAppMainAgent": main,
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"app", "get", "hrn:app:acme.com:support"}, args...), "--server", gql.URL))
	err := root.Execute()
	return out.String(), err
}

func rowsOf4542(t *testing.T, out string) map[string]any {
	t.Helper()
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	got := map[string]any{}
	for _, r := range rows {
		v, present := r["isMainAgent"]
		if !present {
			t.Fatalf("row %v has no isMainAgent key", r["id"])
		}
		got[r["id"].(string)] = v
	}
	return got
}

// Condition 2 and 3: exactly the row whose id equals mainAgent.id is true; every other listed row is false.
func TestAppAgentListMarksOnlyTheRowWhoseIDMatches4542(t *testing.T) {
	out, err := listRun4542(t, twoAgents4542, mainIs4542, "--json")
	if err != nil {
		t.Fatal(err)
	}
	got := rowsOf4542(t, out)
	if got["agt10"] != true || got["agt9"] != false {
		t.Errorf("isMainAgent = %v, want agt10 true, agt9 false", got)
	}
}

// Never the first or oldest install: a main Agent that is not among the listed rows marks nothing.
func TestAppAgentListMarksNothingWhenTheMainIsNotAListedRow4542(t *testing.T) {
	out, err := listRun4542(t, oneHiddenAgent, mainIs4542, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if got := rowsOf4542(t, out); got["agt9"] != false {
		t.Errorf("isMainAgent = %v, want agt9 false (the first row is not the main Agent)", got)
	}
}

func TestAppAgentListTextMarksTheMainRowAndNamesIt4542(t *testing.T) {
	out, err := listRun4542(t, twoAgents4542, mainIs4542)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "main agent: Lead Bot (ama:agent:acme.com:lead)") {
		t.Errorf("no main agent line:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		marked := strings.Contains(line, "main") && strings.Contains(line, "agt")
		if strings.Contains(line, "agt10") != marked && strings.Contains(line, "agt") {
			t.Errorf("only the agt10 row carries the main marker: %q", line)
		}
	}
}

// Condition 1: "none" only for a complete roster with a null main; otherwise the combined wording.
func TestAppAgentListSaysNoneOnlyForACompleteRoster4542(t *testing.T) {
	out, err := listRun4542(t, twoAgents4542, mainNull4542)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "main agent: none\n") || strings.Contains(out, "not visible to you)\nmain") {
		t.Errorf("a complete roster with a null main reads \"none\":\n%s", out)
	}
	out, err = listRun4542(t, oneHiddenAgent, mainNull4542)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "main agent: none, or not visible to you") {
		t.Errorf("a roster with a hidden install must not say plain none:\n%s", out)
	}
}

// An older server refuses the field: the list still answers, prints no main line, and the marker is null (unknown).
func TestAppAgentListOnAnOlderServerPrintsNoMainAndNullMarkers4542(t *testing.T) {
	out, err := listRun4542(t, twoAgents4542, mainOldServer)
	if err != nil {
		t.Fatalf("an older server must not fail the list: %v", err)
	}
	if strings.Contains(out, "main agent:") {
		t.Errorf("printed a main line for a server that has none:\n%s", out)
	}
	out, err = listRun4542(t, twoAgents4542, mainOldServer, "--json")
	if err != nil {
		t.Fatal(err)
	}
	for id, v := range rowsOf4542(t, out) {
		if v != nil {
			t.Errorf("%s isMainAgent = %v, want null on a server with no mainAgent", id, v)
		}
	}
}

// A refusal that is not the missing field fails the command rather than reading as "no main Agent".
func TestAppAgentListFailsOnAnyOtherMainAgentError4542(t *testing.T) {
	_, err := listRun4542(t, twoAgents4542, `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`)
	if err == nil {
		t.Fatal("a server error on the main-agent read was swallowed")
	}
}

func TestAppGetShowsTheMainAgent4542(t *testing.T) {
	out, err := getRun4542(t, mainIs4542, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got["mainAgentId"] != "agt10" || got["mainAgentUrn"] != "ama:agent:acme.com:lead" || got["mainAgentName"] != "Lead Bot" {
		t.Errorf("main agent keys = %v %v %v", got["mainAgentId"], got["mainAgentUrn"], got["mainAgentName"])
	}
	text, err := getRun4542(t, mainIs4542)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "main agent: Lead Bot (ama:agent:acme.com:lead)") {
		t.Errorf("text:\n%s", text)
	}
}

// Condition 1 in app get: a null is one wording, "none, or not visible to you", and the keys stay present and null.
func TestAppGetNullMainAgentIsNoneOrNotVisible4542(t *testing.T) {
	text, err := getRun4542(t, mainNull4542)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "main agent: none, or not visible to you") {
		t.Errorf("text:\n%s", text)
	}
	out, err := getRun4542(t, mainNull4542, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"mainAgentId", "mainAgentUrn", "mainAgentName"} {
		if v, ok := got[k]; !ok || v != nil {
			t.Errorf("%s = %v (present %v), want an explicit null", k, v, ok)
		}
	}
}

func TestAppGetOnAnOlderServerStillAnswers4542(t *testing.T) {
	text, err := getRun4542(t, mainOldServer)
	if err != nil {
		t.Fatalf("an older server must not fail app get: %v", err)
	}
	if strings.Contains(text, "main agent:") {
		t.Errorf("printed a main line for a server that has none:\n%s", text)
	}
}

// Condition 4: the help states what null means and never ties the main Agent to capacity, self-join or uninstall.
func TestMainAgentHelpMakesNoForbiddenClaim4542(t *testing.T) {
	for _, argv := range [][]string{{"app", "get", "--help"}, {"app", "agent", "list", "--help"}} {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs(argv)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		h := strings.ToLower(strings.Join(strings.Fields(out.String()), " "))
		if !strings.Contains(h, "main agent") || !strings.Contains(h, "none, or not visible to you") {
			t.Errorf("%v: the help does not explain the main Agent and a null:\n%s", argv, out.String())
		}
		// Only the sentences that speak of the main Agent: app get's self-join paragraph rightly mentions capacity.
		for _, sentence := range strings.Split(h, ". ") {
			if !strings.Contains(sentence, "main agent") {
				continue
			}
			for _, bad := range []string{"capacity", "self-join", "uninstall", "successor"} {
				if strings.Contains(sentence, bad) {
					t.Errorf("%v: a main Agent sentence makes the forbidden claim %q: %q", argv, bad, sentence)
				}
			}
		}
	}
}
