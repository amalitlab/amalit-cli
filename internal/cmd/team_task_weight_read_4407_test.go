package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// hadron-cli#4407 (hadron-server#8214), PR A: `team task get` shows the task's own weight (AgentTask.weight,
// 1 unless its assignee set it). Read in its own document so the shared task read an older server answers is
// unchanged: a server without the field keeps `task get` working, the line says unknown and --json leaves the
// key out, as for the waiting mark.

func taskGetWeight4407(t *testing.T, weightResp string, args ...string) (string, error) {
	t.Helper()
	_, out, err := run1831(t, map[string]string{
		"AgentTaskGet":    `{"data":{"agentTask":` + taskFieldsJSON + `}}`,
		"AgentTaskWeight": weightResp,
	}, append([]string{"team", "task", "get", "AT0.1"}, args...)...)
	return out, err
}

func TestTaskGetShowsTheTaskWeight4407(t *testing.T) {
	for _, w := range []struct{ in, human, json string }{
		{"2.5", "  weight: 2.5\n", `"weight": 2.5`},
		{"1", "  weight: 1\n", `"weight": 1`},
		{"100", "  weight: 100\n", `"weight": 100`},
	} {
		resp := `{"data":{"agentTask":{"id":"t1","weight":` + w.in + `}}}`
		out, err := taskGetWeight4407(t, resp)
		if err != nil || !strings.Contains(out, w.human) {
			t.Errorf("weight %s: want %q: %v\n%s", w.in, w.human, err, out)
		}
		jout, err := taskGetWeight4407(t, resp, "--json")
		if err != nil || !strings.Contains(jout, w.json) {
			t.Errorf("weight %s: --json lacks %s: %v\n%s", w.in, w.json, err, jout)
		}
	}
}

func TestTaskGetWeightOnAnOlderServer4407(t *testing.T) {
	old := `{"errors":[{"message":"Cannot query field \"weight\" on type \"AgentTask\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	out, err := taskGetWeight4407(t, old)
	if err != nil || !strings.Contains(out, "  weight: unknown (older server)\n") {
		t.Fatalf("an older server's task get still answers and says unknown: %v\n%s", err, out)
	}
	jout, err := taskGetWeight4407(t, old, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(jout), &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["weight"]; ok {
		t.Errorf("an older server's --json leaves the weight key out:\n%s", jout)
	}
	// Any other refusal fails the command: it is not read as an old server.
	if _, err := taskGetWeight4407(t, `{"errors":[{"message":"no.","extensions":{"code":"FORBIDDEN"}}]}`); err == nil {
		t.Fatal("a refusal other than the unknown field must surface")
	}
}

// A task the weight read cannot find (null) leaves the weight unknown; the rest of the task is still shown.
func TestTaskGetWeightNullTaskLeavesItUnknown4407(t *testing.T) {
	out, err := taskGetWeight4407(t, `{"data":{"agentTask":null}}`)
	if err != nil || !strings.Contains(out, "  weight: unknown (older server)\n") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// Split selection: no shared task document selects the weight, so an older server keeps answering them.
func TestNoSharedTaskDocumentSelectsTheWeight4407(t *testing.T) {
	for name, q := range map[string]string{
		"AgentTaskGet": gen.AgentTaskGet_Operation, "AgentTaskGetNoWaiting": gen.AgentTaskGetNoWaiting_Operation,
		"AgentTaskGetNoEndConditions": gen.AgentTaskGetNoEndConditions_Operation, "AgentTaskGetLegacy": gen.AgentTaskGetLegacy_Operation,
		"AgentTaskList": gen.AgentTaskList_Operation,
	} {
		if strings.Contains(q, "weight") {
			t.Errorf("%s selects weight: a server without it would reject the whole document", name)
		}
	}
	if !strings.Contains(gen.AgentTaskWeight_Operation, "weight") {
		t.Error("AgentTaskWeight must select it")
	}
}
