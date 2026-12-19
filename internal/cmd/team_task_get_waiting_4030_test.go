package cmd

// hadron-cli#4030: `team task get` shows the waiting mark (server #6207,
// cor:agt:050:15) beside the status, never as it, and `task list --project`
// sends the offset it is given (and the default) with no `after`.

import (
	"encoding/json"
	"strings"
	"testing"
)

func withWaiting4030(extra string) string {
	return strings.TrimSuffix(taskFieldsJSON, "}") + `,"finishWithChild":true,"endConditions":["PR_FROZEN"],` + extra + `}`
}

func noField4030(name string) string {
	return `{"errors":[{"message":"Cannot query field \"` + name + `\" on type \"AgentTask\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
}

func TestTaskGetShowsWaitingMark4030(t *testing.T) {
	r := taskResponses()
	r["AgentTaskGet"] = `{"data":{"agentTask":` + withWaiting4030(`"waitingReason":"merge freeze","waitingUntil":"2026-12-20T09:00:00Z"`) + `}}`
	_, out, err := runTeamTask(t, r, "team", "task", "get", "task1")
	if err != nil || !strings.Contains(out, "waiting: merge freeze until 2026-12-20T09:00:00Z") {
		t.Fatalf("text %q (%v)", out, err)
	}
	if strings.Contains(strings.SplitN(out, "\n", 2)[0], "waiting") {
		t.Fatalf("the mark must not be the status: %q", out)
	}
	_, out, err = runTeamTask(t, r, "team", "task", "get", "task1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	got := jsonObject3916(t, out)
	if got["waitingReason"] != "merge freeze" || got["waitingUntil"] != "2026-12-20T09:00:00Z" || got["status"] == "WAITING" {
		t.Fatalf("json %s", out)
	}
}

// No mark: the server answers null for both, and the CLI prints that, with the keys present.
func TestTaskGetNoWaitingMark4030(t *testing.T) {
	r := taskResponses()
	r["AgentTaskGet"] = `{"data":{"agentTask":` + withWaiting4030(`"waitingReason":null,"waitingUntil":null`) + `}}`
	_, out, err := runTeamTask(t, r, "team", "task", "get", "task1")
	if err != nil || !strings.Contains(out, "waiting: none") {
		t.Fatalf("text %q (%v)", out, err)
	}
	_, out, err = runTeamTask(t, r, "team", "task", "get", "task1", "--json")
	got := jsonObject3916(t, out)
	reason, hasR := got["waitingReason"]
	until, hasU := got["waitingUntil"]
	if err != nil || !hasR || !hasU || reason != nil || until != nil {
		t.Fatalf("json %s (%v)", out, err)
	}
}

// An older server is unknown, not "no mark"; the keys are left out of --json.
// A server lacking only the waiting fields keeps finishWithChild and endConditions.
func TestTaskGetWaitingOlderServer4030(t *testing.T) {
	r := taskResponses()
	r["AgentTaskGet"] = `{"errors":[` +
		strings.TrimSuffix(strings.TrimPrefix(noField4030("waitingReason"), `{"errors":[`), `]}`) + `,` +
		strings.TrimSuffix(strings.TrimPrefix(noField4030("waitingUntil"), `{"errors":[`), `]}`) + `]}`
	r["AgentTaskGetNoWaiting"] = `{"data":{"agentTask":` + withWaiting4030(`"x":null`) + `}}`
	_, out, err := runTeamTask(t, r, "team", "task", "get", "task1")
	if err != nil || !strings.Contains(out, "waiting: unknown (older server)") ||
		!strings.Contains(out, "finish with child: yes") || !strings.Contains(out, "end conditions: PR_FROZEN") {
		t.Fatalf("text %q (%v)", out, err)
	}
	_, out, err = runTeamTask(t, r, "team", "task", "get", "task1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	got := jsonObject3916(t, out)
	if _, ok := got["waitingReason"]; ok {
		t.Fatalf("waitingReason must be absent: %s", out)
	}
	if _, ok := got["waitingUntil"]; ok {
		t.Fatalf("waitingUntil must be absent: %s", out)
	}
	if got["finishWithChild"] != true {
		t.Fatalf("finishWithChild lost: %s", out)
	}
	var ec struct{ EndConditions []string }
	_ = json.Unmarshal([]byte(out), &ec)
	if len(ec.EndConditions) != 1 {
		t.Fatalf("endConditions lost: %s", out)
	}
}

// A server older still (no endConditions, so no waiting either) falls through the existing ladder.
func TestTaskGetWaitingOldestServer4030(t *testing.T) {
	r := taskResponses()
	r["AgentTaskGet"] = noField4030("endConditions")
	r["AgentTaskGetNoEndConditions"] = `{"data":{"agentTask":` + taskFieldsJSON + `}}`
	_, out, err := runTeamTask(t, r, "team", "task", "get", "task1")
	if err != nil || !strings.Contains(out, "waiting: unknown (older server)") {
		t.Fatalf("text %q (%v)", out, err)
	}
}

func TestTaskListProjectSendsOffset4030(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListProject"] = `{"data":{"agentTasksPage":{"items":[` + startedExternalIDTaskJSON + `],"total":1,"hasMore":false}}}`
	calls, _, err := runTeamTask(t, r, "team", "task", "list", "--project", "task1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	c := waitingCall3916(t, calls, "AgentTaskListProject")
	if off, ok := c.Vars["offset"]; !ok || off != 0.0 {
		t.Fatalf("default offset not sent as 0: %v", c.Vars)
	}
	if _, ok := c.Vars["after"]; ok {
		t.Fatalf("after sent: %v", c.Vars)
	}
	calls, _, err = runTeamTask(t, r, "team", "task", "list", "--project", "task1", "--offset", "40", "--json")
	if err != nil {
		t.Fatal(err)
	}
	c = waitingCall3916(t, calls, "AgentTaskListProject")
	if c.Vars["offset"] != 40.0 {
		t.Fatalf("given offset not sent: %v", c.Vars)
	}
	if _, ok := c.Vars["after"]; ok {
		t.Fatalf("after sent: %v", c.Vars)
	}
}
