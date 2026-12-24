package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// hadron-cli#4407 (hadron-server#8214), PR A: `agent get` shows Agent.weightExpression. The server
// returns the text only to a reader who may manage the Agent, null to everyone else, so the CLI
// cannot tell "none" from "not shown": the human view prints "-" for null and never says "none"; --json
// carries the text or null. A server without the field keeps `agent get` working: the key is absent and
// the human line says unknown, as for the limit.

func agentGetResp4407(expr string) map[string]string {
	return map[string]string{"GetAgent": `{"data":{"agent":` + agentJSON + `}}`, "GetAgentLifecycle": `{"data":{"agent":{"id":"agt1","lifecycle":"LONG_LIVED"}}}`,
		"GetAgentContextCap": `{"data":{"agent":{"id":"agt1","contextCap":null}}}`, "GetAgentWeightExpression": expr}
}

func TestAgentGetShowsTheWeightExpression4407(t *testing.T) {
	text := `{"or":[{"in":["github.com",{"var":"task.source"}]},1]}`
	enc, _ := json.Marshal(text)
	for name, tc := range map[string]struct {
		resp, human string
		jsonWant    string
	}{
		"a text":                   {`{"data":{"agent":{"id":"agt1","weightExpression":` + string(enc) + `}}}`, "  weight expression: " + text + "\n", `"weightExpression": ` + string(enc)},
		"null (none or not shown)": {`{"data":{"agent":{"id":"agt1","weightExpression":null}}}`, "  weight expression: -\n", `"weightExpression": null`},
	} {
		t.Run(name, func(t *testing.T) {
			r := agentGetResp4407(tc.resp)
			_, out, err := runTeamTask(t, r, "agent", "get", "agt1")
			if err != nil || !strings.Contains(out, tc.human) {
				t.Fatalf("human line %q: %v\n%s", tc.human, err, out)
			}
			if strings.Contains(strings.ToLower(out), "weight expression: none") {
				t.Errorf("null must not read as none:\n%s", out)
			}
			_, jout, err := runTeamTask(t, r, "agent", "get", "agt1", "--json")
			if err != nil || !strings.Contains(jout, tc.jsonWant) {
				t.Fatalf("--json lacks %s: %v\n%s", tc.jsonWant, err, jout)
			}
		})
	}
}

func TestAgentGetWeightExpressionOnAnOlderServer4407(t *testing.T) {
	r := agentGetResp4407(`{"errors":[{"message":"Cannot query field \"weightExpression\" on type \"Agent\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`)
	_, out, err := runTeamTask(t, r, "agent", "get", "agt1")
	if err != nil || !strings.Contains(out, "  weight expression: unknown (server before "+api.TaskWeightServerFloor+")\n") {
		t.Fatalf("an older server's get still answers and says unknown: %v\n%s", err, out)
	}
	_, jout, err := runTeamTask(t, r, "agent", "get", "agt1", "--json")
	if err != nil || strings.Contains(jout, "weightExpression") {
		t.Fatalf("an older server's get carries no weightExpression key: %v\n%s", err, jout)
	}
	// Any other refusal is not read as an old server.
	r = agentGetResp4407(`{"errors":[{"message":"no.","extensions":{"code":"FORBIDDEN"}}]}`)
	if _, _, err := runTeamTask(t, r, "agent", "get", "agt1"); err == nil {
		t.Fatal("a refusal other than the unknown field must surface")
	}
}

func TestAgentGetNeutralisesTheWeightExpression4407(t *testing.T) {
	r := agentGetResp4407(`{"data":{"agent":{"id":"agt1","weightExpression":"{\"v\":\"\u001b[31mred\"}"}}}`)
	_, out, err := runTeamTask(t, r, "agent", "get", "agt1")
	if err != nil || strings.ContainsRune(out, 0x1b) {
		t.Fatalf("an escape in the expression reached the terminal: %v\n%q", err, out)
	}
}

// Split selection: no shared agent document selects the expression, so an older server keeps answering them.
func TestNoSharedAgentDocumentSelectsTheWeightExpression4407(t *testing.T) {
	for name, q := range map[string]string{
		"GetAgent": gen.GetAgent_Operation, "CreateAgent": gen.CreateAgent_Operation, "UpdateAgent": gen.UpdateAgent_Operation,
		"GetAgentWaitingTaskWeight": gen.GetAgentWaitingTaskWeight_Operation, "GetAgentOpenTaskLimit": gen.GetAgentOpenTaskLimit_Operation,
	} {
		if strings.Contains(q, "weightExpression") {
			t.Errorf("%s selects weightExpression: a server without it would reject the whole document", name)
		}
	}
	if !strings.Contains(gen.GetAgentWeightExpression_Operation, "weightExpression") {
		t.Error("GetAgentWeightExpression must select it")
	}
}
