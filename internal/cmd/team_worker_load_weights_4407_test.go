package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#4407 (hadron-server#8214), PR A: `team worker load` carries the weight-expression and
// per-worker-limit fields. The server computes every number; the CLI prints them and passes the
// server's answers through. Pins: the --json keys are the server's camelCase names, `inputs` is [] and
// never null, the three nullable fields are null when unset, the human view prints "-" for an
// expression text the viewer may not see (and never says "none" for it), and a golden for the text.

const workerLoadWeights4407 = `{"data":{"teamWorkerLoad":{"appId":"capp1","workerId":"wrk1","asOf":"2026-12-23T20:00:00Z","load":3.5,"openTaskCount":3,
 "openTaskLimit":2,"agentOpenTaskLimit":4,"workerOpenTaskLimit":2,"waitingTaskWeight":0.25,"hasWeightExpression":%s,"weightExpression":%s,
 "holdsSessionEndingTask":false,"hasRoom":true,"tasks":[
 {"taskId":"t1","handle":"AT0.1","status":"STARTED","weight":3,"taskWeight":3,"basis":"EXPRESSION","expressionResult":3.2,"fallbackReason":null,
  "inputs":[{"name":"task.source","value":"github.com"},{"name":"task.weight","value":"3"}],"reason":"started: no open child"},
 {"taskId":"t2","handle":"AT0.2","status":"STARTED","weight":1,"taskWeight":1,"basis":"FALLBACK","expressionResult":null,"fallbackReason":"missing input task.source",
  "inputs":[],"reason":"started: no open child"},
 {"taskId":"t3","handle":null,"status":"STARTED","weight":0.25,"taskWeight":1,"basis":"DEFAULT","expressionResult":null,"fallbackReason":null,
  "inputs":[],"reason":"waiting: 2 open children"}]}}}`

func workerLoadWeightsResp4407(has, text string) map[string]string {
	return map[string]string{"TeamWorkerLoad": strings.Replace(strings.Replace(workerLoadWeights4407, "%s", has, 1), "%s", text, 1)}
}

func TestTeamWorkerLoadJSONCarriesTheWeightFields4407(t *testing.T) {
	_, out, err := runTeamTask(t, workerLoadWeightsResp4407("true", `"{\"var\":\"task.weight\"}"`), "team", "worker", "load", "Iris", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	for k, want := range map[string]any{"agentOpenTaskLimit": 4.0, "workerOpenTaskLimit": 2.0, "hasWeightExpression": true, "weightExpression": `{"var":"task.weight"}`, "openTaskLimit": 2.0} {
		if got[k] != want {
			t.Errorf("%s = %v, want %v:\n%s", k, got[k], want, out)
		}
	}
	tasks := got["tasks"].([]any)
	t1, t2, t3 := tasks[0].(map[string]any), tasks[1].(map[string]any), tasks[2].(map[string]any)
	if t1["basis"] != "EXPRESSION" || t1["expressionResult"] != 3.2 || t1["taskWeight"] != 3.0 || t1["fallbackReason"] != nil {
		t.Errorf("an EXPRESSION task: %v", t1)
	}
	in := t1["inputs"].([]any)
	if len(in) != 2 || in[0].(map[string]any)["name"] != "task.source" || in[0].(map[string]any)["value"] != "github.com" {
		t.Errorf("inputs are name and value as the server gave them: %v", t1["inputs"])
	}
	if t2["basis"] != "FALLBACK" || t2["fallbackReason"] != "missing input task.source" || t2["expressionResult"] != nil {
		t.Errorf("a FALLBACK task: %v", t2)
	}
	if t3["basis"] != "DEFAULT" || t3["taskWeight"] != 1.0 || t3["weight"] != 0.25 {
		t.Errorf("the counted weight and the task's own weight are two numbers: %v", t3)
	}
	// [] and never null, whatever the server sent; the key is present on every task.
	if s, ok := t2["inputs"].([]any); !ok || len(s) != 0 {
		t.Errorf("inputs is [] when empty: %v", t2["inputs"])
	}
}

// The three nullable keys are null (present, not omitted) when the server sends null.
func TestTeamWorkerLoadJSONNullsAreNullNotOmitted4407(t *testing.T) {
	resp := strings.Replace(workerLoadWeights4407, `"workerOpenTaskLimit":2`, `"workerOpenTaskLimit":null`, 1)
	_, out, err := runTeamTask(t, map[string]string{"TeamWorkerLoad": strings.Replace(strings.Replace(resp, "%s", "false", 1), "%s", "null", 1)}, "team", "worker", "load", "Iris", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"weightExpression", "workerOpenTaskLimit"} {
		if v, ok := got[k]; !ok || string(v) != "null" {
			t.Errorf("%s must be present and null, got %q (present=%v):\n%s", k, v, ok, out)
		}
	}
	var tasks []map[string]json.RawMessage
	if err := json.Unmarshal(got["tasks"], &tasks); err != nil {
		t.Fatal(err)
	}
	if v, ok := tasks[1]["expressionResult"]; !ok || string(v) != "null" {
		t.Errorf("expressionResult must be present and null: %q (present=%v)", v, ok)
	}
}

// The human view: "-" for a text the viewer may not see, yes/no for hasWeightExpression, never "none".
func TestTeamWorkerLoadHumanNeverSaysNoneForAHiddenExpression4407(t *testing.T) {
	_, hidden, err := runTeamTask(t, workerLoadWeightsResp4407("true", "null"), "team", "worker", "load", "Iris")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hidden, "weight expression: yes   text: -") {
		t.Errorf("an expression the viewer may not read prints yes and a dash:\n%s", hidden)
	}
	_, shown, _ := runTeamTask(t, workerLoadWeightsResp4407("true", `"{\"var\":\"task.weight\"}"`), "team", "worker", "load", "Iris")
	if !strings.Contains(shown, `weight expression: yes   text: {"var":"task.weight"}`) {
		t.Errorf("the text is printed as given:\n%s", shown)
	}
	_, none, _ := runTeamTask(t, workerLoadWeightsResp4407("false", "null"), "team", "worker", "load", "Iris")
	if !strings.Contains(none, "weight expression: no") || strings.Contains(none, "text:") {
		t.Errorf("no expression: no text part:\n%s", none)
	}
	for _, out := range []string{hidden, shown, none} {
		if strings.Contains(strings.ToLower(out), "none") {
			t.Errorf("the human view must not say none:\n%s", out)
		}
	}
}

// Golden: the whole human output of `team worker load`, so any change to it is deliberate.
func TestTeamWorkerLoadHumanGolden4407(t *testing.T) {
	_, out, err := runTeamTask(t, workerLoadWeightsResp4407("true", "null"), "team", "worker", "load", "Iris")
	if err != nil {
		t.Fatal(err)
	}
	want := `worker wrk1   as of 2026-12-23T20:00:00Z
load 3.5 of 2   open tasks 3   waiting-task weight 0.25   room: yes
limit: agent 4   worker 2   weight expression: yes   text: -
room is the matcher's room test only; it does not promise a match
TASK   STATUS   WEIGHT  OWN  BASIS       REASON
AT0.1  STARTED  3       3    EXPRESSION  started: no open child
AT0.2  STARTED  1       1    FALLBACK    started: no open child
t3     STARTED  0.25    1    DEFAULT     waiting: 2 open children
AT0.1: expression gave 3.2; read task.source=github.com, task.weight=3
AT0.2: expression gave no weight: missing input task.source
`
	if out != want {
		t.Errorf("golden mismatch.\n--- got\n%s--- want\n%s", out, want)
	}
}

// A server's text is neutralised in every new cell.
func TestTeamWorkerLoadNeutralisesTheServersWeightText4407(t *testing.T) {
	resp := strings.Replace(workerLoadWeights4407, `"missing input task.source"`, `"bad \u001b[31mred"`, 1)
	resp = strings.Replace(resp, `"github.com"`, `"x\u001b[2Jy"`, 1)
	_, out, err := runTeamTask(t, map[string]string{"TeamWorkerLoad": strings.Replace(strings.Replace(resp, "%s", "true", 1), "%s", `"{\"v\":\"\u001b[31m\"}"`, 1)}, "team", "worker", "load", "Iris")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(out, 0x1b) {
		t.Errorf("an escape from the server reached the terminal:\n%q", out)
	}
}

// An older server (before the weight fields) rejects the document at validation: a usage refusal naming
// the date, for every one of the new names.
func TestTeamWorkerLoadOnAServerBeforeTheWeightFieldsIsAClearRefusal4407(t *testing.T) {
	for _, tc := range []struct{ field, typ string }{
		{"agentOpenTaskLimit", "TeamWorkerLoad"}, {"workerOpenTaskLimit", "TeamWorkerLoad"}, {"hasWeightExpression", "TeamWorkerLoad"},
		{"weightExpression", "TeamWorkerLoad"}, {"taskWeight", "TeamWorkerLoadTask"}, {"basis", "TeamWorkerLoadTask"},
		{"expressionResult", "TeamWorkerLoadTask"}, {"inputs", "TeamWorkerLoadTask"}, {"fallbackReason", "TeamWorkerLoadTask"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			_, _, err := runTeamTask(t, map[string]string{"TeamWorkerLoad": `{"errors":[{"message":"Cannot query field \"` + tc.field + `\" on type \"` + tc.typ + `\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`},
				"team", "worker", "load", "Iris")
			if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), api.TaskWeightServerFloor) {
				t.Fatalf("want a usage refusal naming %s: %v", api.TaskWeightServerFloor, err)
			}
		})
	}
	// A rejection of some other field is not read as this one.
	_, _, err := runTeamTask(t, map[string]string{"TeamWorkerLoad": `{"errors":[{"message":"Cannot query field \"somethingElse\" on type \"TeamWorkerLoad\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`},
		"team", "worker", "load", "Iris")
	if err != nil && strings.Contains(err.Error(), api.TaskWeightServerFloor) {
		t.Fatalf("another field's rejection is not this server floor: %v", err)
	}
}

func TestTeamWorkerLoadHelpDoesNotStateTheLimitsAsLaw4407(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "worker", "load", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := flat(out.String())
	for _, banned := range []string{"0.1 to 100", "lower-only", "1 to 100"} {
		if strings.Contains(help, banned) {
			t.Errorf("help states a server limit as law (%q)", banned)
		}
	}
	if !strings.Contains(help, api.TaskWeightServerFloor) {
		t.Errorf("help names the server floor %s", api.TaskWeightServerFloor)
	}
}

// A worker with no limit of its own follows its Agent's: the human view prints a dash for it, never 0.
func TestTeamWorkerLoadHumanDashForAWorkerWithNoOwnLimit4407(t *testing.T) {
	resp := strings.Replace(workerLoadWeights4407, `"workerOpenTaskLimit":2`, `"workerOpenTaskLimit":null`, 1)
	_, out, err := runTeamTask(t, map[string]string{"TeamWorkerLoad": strings.Replace(strings.Replace(resp, "%s", "false", 1), "%s", "null", 1)}, "team", "worker", "load", "Iris")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "limit: agent 4   worker -   weight expression: no") {
		t.Errorf("a missing own limit is a dash:\n%s", out)
	}
}
