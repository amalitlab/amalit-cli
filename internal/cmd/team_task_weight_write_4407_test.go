package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#4407 (hadron-server#8214), PR B: `team task weight <task> <weight>`. The CLI sends the number as typed
// and the server judges it; it refuses only what cannot be sent (not a number, NaN, an infinity). Every server
// refusal passes through with its code and exit. The variables on the wire are exactly {taskRef, weight}.

func weightResp4407(w string) map[string]string {
	task := strings.Replace(taskFieldsJSON, `"result":null}`, `"result":null,"weight":`+w+`}`, 1)
	return map[string]string{"AgentTaskSetWeight": `{"data":{"setAgentTaskWeight":` + task + `}}`}
}

func TestTaskWeightSendsExactlyTheTaskAndTheNumber4407(t *testing.T) {
	calls, out, err := runTeamTask(t, weightResp4407("2.5"), "team", "task", "weight", "task1", "2.5")
	if err != nil {
		t.Fatal(err)
	}
	c := findCall(t, calls, "AgentTaskSetWeight")
	var vars map[string]json.RawMessage
	if err := json.Unmarshal(c.RawVars, &vars); err != nil {
		t.Fatal(err)
	}
	if len(vars) != 2 || string(vars["weight"]) != "2.5" || !strings.Contains(string(vars["taskRef"]), "task1") {
		t.Fatalf("variables must be exactly {taskRef, weight}: %s", c.RawVars)
	}
	if !strings.Contains(out, "weight 2.5") {
		t.Errorf("the receipt shows the weight the server returned:\n%s", out)
	}
	_, jout, err := runTeamTask(t, weightResp4407("2.5"), "team", "task", "weight", "task1", "2.5", "--json")
	if err != nil || !strings.Contains(jout, `"weight": 2.5`) || !strings.Contains(jout, `"warnings": []`) {
		t.Fatalf("--json: %v\n%s", err, jout)
	}
}

// The CLI checks no range and no decimals: each of these goes to the server as typed, and the server's refusal is shown.
func TestTaskWeightIsSentAsTypedAndTheServerJudges4407(t *testing.T) {
	const refused = `{"errors":[{"message":"weight must be 0.1 to 100 with at most two decimal places","extensions":{"code":"BAD_USER_INPUT"}}]}`
	for typed, want := range map[string]float64{"0": 0, "0.05": 0.05, "0.255": 0.255, "100.01": 100.01, "1e3": 1000, "007": 7} {
		t.Run(typed, func(t *testing.T) {
			calls, _, err := runTeamTask(t, map[string]string{"AgentTaskSetWeight": refused}, "team", "task", "weight", "task1", typed)
			if err == nil || !strings.Contains(err.Error(), "weight must be 0.1 to 100") {
				t.Fatalf("the server's refusal text must reach the user: %v", err)
			}
			if got := exitCodeFor(err); got != exitcode.Usage {
				t.Errorf("BAD_USER_INPUT exits %d, got %d", exitcode.Usage, got)
			}
			if v, ok := findCall(t, calls, "AgentTaskSetWeight").Vars["weight"]; !ok || v != want {
				t.Errorf("%s must be sent as %v, got %v (present=%v)", typed, want, v, ok)
			}
		})
	}
}

// What cannot be sent at all is a usage error before any request.
func TestTaskWeightNotANumberIsAUsageErrorBeforeAnyRequest4407(t *testing.T) {
	for _, bad := range []string{"heavy", "", "NaN", "Inf", "+Inf", "-Inf", "1,5", "2.5kg", "0x1p-2", "infinity", "1e999", "1_0"} {
		t.Run(bad, func(t *testing.T) {
			calls, _, err := runTeamTask(t, weightResp4407("1"), "team", "task", "weight", "task1", bad)
			if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("want a usage error, got %v", err)
			}
			if n := countOps4407(calls, "AgentTaskSetWeight"); n != 0 {
				t.Errorf("%d requests went out", n)
			}
		})
	}
	// Exactly two arguments.
	if _, _, err := runTeamTask(t, weightResp4407("1"), "team", "task", "weight", "task1"); err == nil || exitCodeFor(err) != exitcode.Usage {
		t.Errorf("a missing weight is a usage error: %v", err)
	}
}

func countOps4407(calls *[]attnCall, op string) int {
	n := 0
	for _, c := range *calls {
		if c.Op == op {
			n++
		}
	}
	return n
}

// The server's other refusals keep their code (task commands carry it as a prefix) and exit.
func TestTaskWeightRefusalsKeepTheServersCode4407(t *testing.T) {
	for code, exit := range map[string]int{"TASK_NOT_ASSIGNEE": exitcode.Forbidden, "TASK_ENDED": exitcode.Conflict, "TASK_NOT_FOUND": exitcode.NotFound} {
		t.Run(code, func(t *testing.T) {
			_, _, err := runTeamTask(t, map[string]string{"AgentTaskSetWeight": `{"errors":[{"message":"nope","extensions":{"code":"` + code + `"}}]}`}, "team", "task", "weight", "task1", "2")
			if err == nil || !strings.Contains(err.Error(), code+": nope") {
				t.Fatalf("the server's code and text must reach the user: %v", err)
			}
			if got := exitCodeFor(err); got != exit {
				t.Errorf("%s exits %d, want %d", code, got, exit)
			}
		})
	}
}

// A server without the write refuses it by validation: a usage error naming the date; any other refusal is not read so.
func TestTaskWeightOnAServerBeforeTheWriteIsAClearRefusal4407(t *testing.T) {
	_, _, err := runTeamTask(t, map[string]string{"AgentTaskSetWeight": `{"errors":[{"message":"Cannot query field \"setAgentTaskWeight\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`}, "team", "task", "weight", "task1", "2")
	if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), api.TaskWeightServerFloor) {
		t.Fatalf("want a usage refusal naming %s: %v", api.TaskWeightServerFloor, err)
	}
	_, _, err = runTeamTask(t, map[string]string{"AgentTaskSetWeight": `{"errors":[{"message":"no.","extensions":{"code":"FORBIDDEN"}}]}`}, "team", "task", "weight", "task1", "2")
	if err == nil || strings.Contains(err.Error(), api.TaskWeightServerFloor) {
		t.Fatalf("a FORBIDDEN is not an old server: %v", err)
	}
}

func TestTaskWeightHelpStatesNoLimitAsLaw4407(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "task", "weight", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := flat(out.String())
	for _, banned := range []string{"0.1 to 100", "0.1 and 100", "two decimal", "at most two"} {
		if strings.Contains(help, banned) {
			t.Errorf("help states a server limit as law (%q)", banned)
		}
	}
	for _, want := range []string{"the server judges", "TASK_NOT_ASSIGNEE", "Needs server 2026-12-23 or later"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}
