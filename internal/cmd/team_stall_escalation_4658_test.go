package cmd

// hadron-cli#4658 (amalit-server#9338, cor:agt:060:06): `team stall-schedule get|set --escalation-wait-minutes`.

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// The ladder's newest rung. An unstaged one is answered as a server without the field (team_attention_test.go).
var escalationRungOps4658 = map[string]bool{
	"TeamStallScheduleEscalation":              true,
	"TeamStallScheduleSetEscalation":           true,
	"TeamStallScheduleSetInstructedEscalation": true,
}

const escalationSkew4658 = `{"errors":[{"message":"Cannot query field \"escalationWaitMinutes\" on type \"AgentTaskStallSchedule\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`

func escalationAnswer4658(minutes string) string {
	return strings.Replace(stallScheduleJSON, `"updatedAt"`, `"escalationWaitMinutes":`+minutes+`,"updatedAt"`, 1)
}

func escalationResponses4658(minutes string) map[string]string {
	r := stallResponses()
	a := escalationAnswer4658(minutes)
	r["TeamStallScheduleEscalation"] = `{"data":{"agentTaskStallSchedule":` + a + `}}`
	r["TeamStallScheduleSetEscalation"] = `{"data":{"setAgentTaskStallSchedule":` + a + `}}`
	return r
}

func stallSetInputOf4658(t *testing.T, calls *[]attnCall, op string) map[string]any {
	t.Helper()
	for _, c := range *calls {
		if c.Op == op {
			in, ok := c.Vars["input"].(map[string]any)
			if !ok {
				t.Fatalf("input %#v", c.Vars["input"])
			}
			return in
		}
	}
	t.Fatalf("no %s call", op)
	return nil
}

// 0 is a value, not "left out"; default is null; no flag sends no key.
func TestStallScheduleEscalationWire4658(t *testing.T) {
	for _, tc := range []struct {
		value string
		wire  any
	}{{"0", 0.0}, {"15", 15.0}, {"default", nil}, {"DEFAULT", nil}} {
		calls, out, err := runTeamTask(t, escalationResponses4658("15"), "team", "stall-schedule", "set", "--escalation-wait-minutes", tc.value, "--json")
		if err != nil {
			t.Fatalf("%s: %v", tc.value, err)
		}
		in := stallSetInputOf4658(t, calls, "TeamStallScheduleSetEscalation")
		if v, ok := in["escalationWaitMinutes"]; !ok || v != tc.wire || len(in) != 1 {
			t.Errorf("%s: input %v", tc.value, in)
		}
		if got := jsonObject3916(t, out); got["escalationWaitMinutes"] != 15.0 {
			t.Errorf("%s: output %s", tc.value, out)
		}
	}
	calls, _, err := runTeamTask(t, escalationResponses4658("0"), "team", "stall-schedule", "set", "--assignment-minutes", "30")
	if err != nil {
		t.Fatal(err)
	}
	if in := stallSetInputOf4658(t, calls, "TeamStallScheduleSetEscalation"); len(in) != 1 || in["assignmentMinutes"] != 30.0 {
		t.Errorf("without the flag the field must not be sent: %v", in)
	}
}

// The CLI checks no range of its own: a value over the limits is sent and the server's refusal is printed unchanged,
// for either limit (10080 or assignmentMinutes less 2).
func TestStallScheduleEscalationServerRefusalUnchanged4658(t *testing.T) {
	for _, msg := range []string{
		"escalationWaitMinutes must be 0 to 10080.",
		"escalationWaitMinutes must be at most assignmentMinutes less 2 (28).",
	} {
		r := escalationResponses4658("0")
		r["TeamStallScheduleSetEscalation"] = `{"errors":[{"message":"` + msg + `","extensions":{"code":"BAD_USER_INPUT"}}]}`
		calls, _, err := runTeamTask(t, r, "team", "stall-schedule", "set", "--escalation-wait-minutes", "20000")
		if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), msg) {
			t.Fatalf("want the server's refusal %q with exit 2, got %v", msg, err)
		}
		if in := stallSetInputOf4658(t, calls, "TeamStallScheduleSetEscalation"); in["escalationWaitMinutes"] != 20000.0 {
			t.Errorf("the value was not sent as given: %v", in)
		}
		for _, c := range *calls {
			if c.Op != "TeamStallScheduleSetEscalation" && strings.HasPrefix(c.Op, "TeamStallScheduleSet") {
				t.Errorf("a refusal must not fall to an older rung: %s", c.Op)
			}
		}
	}
}

func TestStallScheduleEscalationShownByGetAndSet4658(t *testing.T) {
	_, out, err := runTeamTask(t, escalationResponses4658("45"), "team", "stall-schedule", "get")
	if err != nil || !strings.Contains(out, "escalation wait") || !strings.Contains(out, "45 min") {
		t.Fatalf("get text: %v %q", err, out)
	}
	_, out, err = runTeamTask(t, escalationResponses4658("0"), "team", "stall-schedule", "get", "--json")
	if got := jsonObject3916(t, out); err != nil || got["escalationWaitMinutes"] != 0.0 {
		t.Fatalf("get --json: %v %q", err, out)
	}
	_, out, err = runTeamTask(t, escalationResponses4658("45"), "team", "stall-schedule", "set", "--escalation-wait-minutes", "45")
	if err != nil || !strings.Contains(out, "escalation wait") || !strings.Contains(out, "45 min") {
		t.Fatalf("set text: %v %q", err, out)
	}
}

// An older server: get and the other flags keep working and the value reads "not available (older server)"; a set of
// the flag fails and changes nothing, for the plain and the instructed call.
func TestStallScheduleEscalationOlderServer4658(t *testing.T) {
	r := stallResponses() // the new rung is unstaged: answered as a server without the field
	_, out, err := runTeamTask(t, r, "team", "stall-schedule", "get")
	if err != nil || !strings.Contains(out, "escalation wait") || !strings.Contains(out, "not available (older server)") {
		t.Fatalf("get: %v %q", err, out)
	}
	_, out, err = runTeamTask(t, r, "team", "stall-schedule", "get", "--json")
	if got := jsonObject3916(t, out); err != nil || got["escalationWaitMinutes"] != nil {
		t.Fatalf("get --json: %v %q", err, out)
	}
	if _, _, err = runTeamTask(t, r, "team", "stall-schedule", "set", "--no-progress-minutes", "5"); err != nil {
		t.Fatalf("an unrelated set must still work: %v", err)
	}
	for _, argv := range [][]string{
		{"set", "--escalation-wait-minutes", "10", "--no-progress-minutes", "5"},
		{"set", "--escalation-wait-minutes", "10", "--instruction", "task:task1"},
	} {
		calls, _, err := runTeamTask(t, r, append([]string{"team", "stall-schedule"}, argv...)...)
		if err == nil || exitCodeFor(err) != exitcode.Unavailable || !strings.Contains(err.Error(), "--escalation-wait-minutes") {
			t.Fatalf("%v: want an unavailable refusal naming the flag, got %v", argv, err)
		}
		for _, c := range *calls {
			if c.Op == "TeamStallScheduleSetRelaunch" || c.Op == "TeamStallScheduleSetNoWaiting" || c.Op == "TeamStallScheduleSet" || c.Op == "TeamStallScheduleSetInstructedRelaunch" {
				t.Errorf("%v: a refused set must not be retried without the value: %s", argv, c.Op)
			}
		}
	}
}

func TestStallScheduleEscalationHelp4658(t *testing.T) {
	_, out, err := runTeamTask(t, stallResponses(), "team", "stall-schedule", "set", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--escalation-wait-minutes", "0 to 10080", "no wait", "cheaper", "less 2 minutes", "--assignment-minutes"} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}
