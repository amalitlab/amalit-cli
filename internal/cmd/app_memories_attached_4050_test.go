package cmd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// cli#4050 (companion of hadron-server#6563): appMemoryScope has a new source
// kind, ATTACHED (agentId null): a memory attached to the App itself. It comes
// alone or beside another source.
const appMemoryScopeAttachedResp = `{"data":{"appMemoryScope":{"total":2,"items":[
	{"memoryId":"m1","memoryUrn":"hrn:mem:acme.com:handbook","name":"Handbook","class":"knowledge",
	 "sources":[{"kind":"ATTACHED","agentId":null}],"viewerCanWrite":false},
	{"memoryId":"m2","memoryUrn":"hrn:mem:acme.com:runbooks","name":"Runbooks","class":"knowledge",
	 "sources":[{"kind":"AGENT_LINK","agentId":"agt-iris"},{"kind":"ATTACHED","agentId":null}],"viewerCanWrite":true}]}}}`

func TestAppMemories4050AttachedRows(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		url, _, order := appMemoriesFake(t, appMemoryScopeAttachedResp)
		f, out := testFactory(t)
		root := NewRootCmd(f)
		args := []string{"app", "memories", "hrn:app:acme.com:eng-team", "--server", url}
		if asJSON {
			args = append(args, "--json")
		}
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("json=%v: execute: %v", asJSON, err)
		}
		// ATTACHED names no Agent: the one lookup is AGENT_LINK's.
		if got := strings.Join(*order, ","); got != "AppMemoryScope,AppScopeAgentName" {
			t.Errorf("json=%v: operations = %s", asJSON, got)
		}
		if !asJSON {
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			if len(lines) != 3 {
				t.Fatalf("want header + 2 rows:\n%s", out.String())
			}
			if !strings.Contains(lines[1], "ATTACHED") || strings.Contains(lines[1], "ATTACHED (") {
				t.Errorf("attached-only row shows the bare kind: %q", lines[1])
			}
			if !strings.Contains(lines[2], "AGENT_LINK (Iris), ATTACHED") || strings.Contains(lines[2], "ATTACHED (") {
				t.Errorf("row with both sources: %q", lines[2])
			}
			continue
		}
		var page struct {
			Items []struct {
				Sources     []map[string]any `json:"sources"`
				WriteTarget bool             `json:"writeTarget"`
			} `json:"items"`
		}
		if err := json.Unmarshal([]byte(out.String()), &page); err != nil {
			t.Fatalf("json: %v\n%s", err, out.String())
		}
		got, _ := json.Marshal(page.Items)
		want := `[{"sources":[{"agentId":null,"agentName":null,"kind":"ATTACHED"}],"writeTarget":false},` +
			`{"sources":[{"agentId":"agt-iris","agentName":"Iris","kind":"AGENT_LINK"},{"agentId":null,"agentName":null,"kind":"ATTACHED"}],"writeTarget":true}]`
		if string(got) != want {
			t.Errorf("items = %s", got)
		}
	}
}

// The help and the agent contract name the kind and say who is shown it.
func TestAppMemories4050HelpNamesAttached(t *testing.T) {
	f, _ := testFactory(t)
	cmd, _, err := NewRootCmd(f).Find([]string{"app", "memories"})
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Join(strings.Fields(cmd.Long), " ")
	for _, want := range []string{
		`ATTACHED a memory attached to the App itself ("hadron memory attach")`,
		"ATTACHED is shown only to a caller who can read the memory, and a memory in scope only because it is attached is listed only to them, so two members of one App can see different lists",
		"Being listed gives no access",
	} {
		if !strings.Contains(long, want) {
			t.Errorf("help lacks %q", want)
		}
	}
	usage, err := os.ReadFile("agentic/agentic-usage.md")
	if err != nil {
		t.Fatal(err)
	}
	line := ""
	for _, l := range strings.Split(string(usage), "\n") {
		if strings.HasPrefix(l, "hadron app memories ") {
			line = l
		}
	}
	for _, want := range []string{"|APP_MEMORY|ATTACHED;", "shown only to a caller who can read the memory", "in scope only because it is attached is listed only to them", "being listed gives no access"} {
		if !strings.Contains(line, want) {
			t.Errorf("agentic-usage line lacks %q", want)
		}
	}
}
