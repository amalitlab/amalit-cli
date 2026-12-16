package cmd

// hadron-cli#3916 (server #6207, cor:agt:050:15 "A task waiting on a gate"):
// set and clear a started task's waiting mark, `team stall-schedule set
// --waiting-max-minutes`, and `team task list --project`. Rows follow the
// spec check's acceptance 1-5.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

func waitingTask3916(extra string) string {
	return strings.TrimSuffix(startedExternalIDTaskJSON, "}") + "," + extra + "}"
}

func waitingResponses3916() map[string]string {
	r := taskResponses()
	r["AgentTaskSetWaiting"] = `{"data":{"setAgentTaskWaiting":` +
		waitingTask3916(`"waitingReason":"merge freeze","waitingUntil":"2026-12-16T12:00:00Z"`) + `}}`
	r["AgentTaskClearWaiting"] = `{"data":{"clearAgentTaskWaiting":` +
		waitingTask3916(`"waitingReason":null,"waitingUntil":null`) + `}}`
	return r
}

func waitingCall3916(t *testing.T, calls *[]attnCall, op string) attnCall {
	t.Helper()
	for _, c := range *calls {
		if c.Op == op {
			return c
		}
	}
	t.Fatalf("no %s call in %v", op, *calls)
	return attnCall{}
}

func jsonObject3916(t *testing.T, out string) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, out)
	}
	return got
}

func TestTaskSetWaiting3916(t *testing.T) {
	calls, out, err := runTeamTask(t, waitingResponses3916(), "team", "task", "set-waiting", "task2",
		"--reason", "merge freeze", "--until", "2026-12-16T12:00:00Z", "--json")
	if err != nil {
		t.Fatal(err)
	}
	c := waitingCall3916(t, calls, "AgentTaskSetWaiting")
	if c.Vars["taskRef"] != "task2" || c.Vars["reason"] != "merge freeze" || c.Vars["until"] != "2026-12-16T12:00:00Z" {
		t.Fatalf("variables %v", c.Vars)
	}
	got := jsonObject3916(t, out)
	if got["status"] != "STARTED" || got["waitingReason"] != "merge freeze" || got["waitingUntil"] != "2026-12-16T12:00:00Z" {
		t.Fatalf("output %s", out)
	}
	if w, ok := got["warnings"].([]any); !ok || len(w) != 0 {
		t.Fatalf("warnings must be [], got %v", got["warnings"])
	}
}

func TestTaskClearWaiting3916(t *testing.T) {
	calls, out, err := runTeamTask(t, waitingResponses3916(), "team", "task", "clear-waiting", "task2", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if c := waitingCall3916(t, calls, "AgentTaskClearWaiting"); c.Vars["taskRef"] != "task2" {
		t.Fatalf("variables %v", c.Vars)
	}
	got := jsonObject3916(t, out)
	for _, k := range []string{"waitingReason", "waitingUntil"} {
		if v, ok := got[k]; !ok || v != nil {
			t.Fatalf("%s must be present and null: %s", k, out)
		}
	}
}

func TestTaskWaitingText3916(t *testing.T) {
	_, out, err := runTeamTask(t, waitingResponses3916(), "team", "task", "set-waiting", "task2", "--reason", "merge freeze")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"✓", "task2", "STARTED", "2026-12-16T12:00:00Z", "merge freeze"} {
		if !strings.Contains(out, want) {
			t.Fatalf("set receipt missing %q: %q", want, out)
		}
	}
	_, out, err = runTeamTask(t, waitingResponses3916(), "team", "task", "clear-waiting", "task2")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"✓", "task2", "STARTED", "no waiting mark"} {
		if !strings.Contains(out, want) {
			t.Fatalf("clear receipt missing %q: %q", want, out)
		}
	}
}

// Acceptance 3: no --until, no `until` on the wire. The server's bounds are
// Proposed, so what the user gives is sent: a blank or over-long reason and a
// past end reach the server, which judges them.
func TestTaskSetWaitingSendsWhatIsGiven3916(t *testing.T) {
	long := strings.Repeat("x", 2001)
	for _, reason := range []string{"r", "", "   ", long} {
		calls, _, err := runTeamTask(t, waitingResponses3916(), "team", "task", "set-waiting", "task2", "--reason", reason)
		if err != nil {
			t.Fatal(err)
		}
		c := waitingCall3916(t, calls, "AgentTaskSetWaiting")
		if _, present := c.Vars["until"]; present {
			t.Fatalf("until must be omitted: %v", c.Vars)
		}
		if c.Vars["reason"] != reason {
			t.Fatalf("reason sent as %q", c.Vars["reason"])
		}
	}
	calls, _, err := runTeamTask(t, waitingResponses3916(), "team", "task", "set-waiting", "task2", "--reason", "r", "--until", "2001-01-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if c := waitingCall3916(t, calls, "AgentTaskSetWaiting"); c.Vars["until"] != "2001-01-01T00:00:00Z" {
		t.Fatalf("until %v", c.Vars["until"])
	}
}

func TestTaskSetWaitingLocalRefusals3916(t *testing.T) {
	for name, argv := range map[string][]string{
		"no reason":   {"task2"},
		"bad until":   {"task2", "--reason", "r", "--until", "tomorrow"},
		"empty until": {"task2", "--reason", "r", "--until", ""},
	} {
		t.Run(name, func(t *testing.T) {
			calls, _, err := runTeamTask(t, waitingResponses3916(), append([]string{"team", "task", "set-waiting"}, argv...)...)
			if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("want a usage refusal, got %v", err)
			}
			if len(*calls) != 0 {
				t.Fatalf("nothing may be sent: %v", *calls)
			}
		})
	}
}

// Acceptance 2 and 3: the server's refusals pass through with their code.
func TestTaskWaitingServerRefusals3916(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		op   string
		code string
		exit int
	}{
		{[]string{"set-waiting", "task2", "--reason", "r"}, "AgentTaskSetWaiting", "TASK_NOT_OWNER", exitcode.Forbidden},
		{[]string{"clear-waiting", "task2"}, "AgentTaskClearWaiting", "TASK_NOT_OWNER", exitcode.Forbidden},
		{[]string{"set-waiting", "task2", "--reason", "r", "--until", "2099-01-01T00:00:00Z"}, "AgentTaskSetWaiting", "BAD_USER_INPUT", exitcode.Usage},
		{[]string{"clear-waiting", "nope"}, "AgentTaskClearWaiting", "TASK_NOT_FOUND", exitcode.NotFound},
		{[]string{"set-waiting", "task2", "--reason", "r"}, "AgentTaskSetWaiting", "TASK_INVALID_TRANSITION", exitcode.Conflict},
	} {
		r := waitingResponses3916()
		r[tc.op] = `{"errors":[{"message":"server says no.","extensions":{"code":"` + tc.code + `"}}]}`
		_, out, err := runTeamTask(t, r, append([]string{"team", "task"}, tc.argv...)...)
		if err == nil || exitCodeFor(err) != tc.exit || !strings.Contains(err.Error(), "server says no.") {
			t.Fatalf("%s: exit %d err %v, want exit %d", tc.code, exitCodeFor(err), err, tc.exit)
		}
		if strings.Contains(out, "✓") {
			t.Fatalf("%s: receipt before a refusal: %q", tc.code, out)
		}
	}
}

// Acceptance 4.
func TestStallScheduleWaitingMax3916(t *testing.T) {
	answer := strings.Replace(stallScheduleJSON, `"updatedAt"`, `"waitingMaxMinutes":600,"updatedAt"`, 1)
	for _, tc := range []struct {
		value string
		wire  any
	}{{"600", 600.0}, {"default", nil}, {"20000", 20000.0}} {
		r := stallResponses()
		r["TeamStallScheduleSetRelaunch"] = `{"data":{"setAgentTaskStallSchedule":` + answer + `}}`
		calls, out, err := runTeamTask(t, r, "team", "stall-schedule", "set", "--waiting-max-minutes", tc.value, "--json")
		if err != nil {
			t.Fatal(err)
		}
		in := stallSetInput(t, calls)
		if v, ok := in["waitingMaxMinutes"]; !ok || v != tc.wire || len(in) != 1 {
			t.Fatalf("%s: input %v", tc.value, in)
		}
		if got := jsonObject3916(t, out); got["waitingMaxMinutes"] != 600.0 {
			t.Fatalf("output %s", out)
		}
	}
	r := stallResponses()
	r["TeamStallScheduleRelaunch"] = `{"data":{"agentTaskStallSchedule":` + answer + `}}`
	_, out, err := runTeamTask(t, r, "team", "stall-schedule", "get")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "waiting limit") || !strings.Contains(out, "600 min") {
		t.Fatalf("table %s", out)
	}
}

const waitingSkew3916 = `{"errors":[{"message":"Cannot query field \"waitingMaxMinutes\" on type \"AgentTaskStallSchedule\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`

// A server without the field: a read or an unrelated set falls back and says
// the value is not available; a set of it changes nothing.
func TestStallScheduleWaitingMaxOlderServer3916(t *testing.T) {
	old := strings.Replace(stallScheduleJSON, `"waitingMaxMinutes":1440,`, "", 1)
	r := stallResponses()
	r["TeamStallScheduleRelaunch"] = waitingSkew3916
	r["TeamStallScheduleSetRelaunch"] = waitingSkew3916
	r["TeamStallScheduleNoWaiting"] = `{"data":{"agentTaskStallSchedule":` + old + `}}`
	r["TeamStallScheduleSetNoWaiting"] = `{"data":{"setAgentTaskStallSchedule":` + old + `}}`
	for _, argv := range [][]string{{"get"}, {"set", "--relaunch-alarm-minutes", "5"}} {
		_, out, err := runTeamTask(t, r, append(append([]string{"team", "stall-schedule"}, argv...), "--json")...)
		if err != nil {
			t.Fatal(err)
		}
		got := jsonObject3916(t, out)
		if v, ok := got["waitingMaxMinutes"]; !ok || v != nil || got["relaunchAlarmMinutes"] != 60.0 {
			t.Fatalf("%v: %s", argv, out)
		}
	}
	calls, _, err := runTeamTask(t, r, "team", "stall-schedule", "set", "--waiting-max-minutes", "600", "--no-progress-minutes", "5")
	if err == nil || exitCodeFor(err) != exitcode.Unavailable || !strings.Contains(err.Error(), "--waiting-max-minutes") {
		t.Fatalf("want an unavailable refusal, got %v", err)
	}
	for _, c := range *calls {
		if strings.HasSuffix(c.Op, "NoWaiting") || c.Op == "TeamStallScheduleSet" {
			t.Fatalf("a refused set must not be retried without the value: %s", c.Op)
		}
	}
}

// Acceptance 5: the ref goes to the server as given, with the other filters.
func TestTaskListProject3916(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListProject"] = `{"data":{"agentTasksPage":{"items":[` + startedExternalIDTaskJSON + `],"total":1,"hasMore":false}}}`
	calls, out, err := runTeamTask(t, r, "team", "task", "list", "--project", "task1", "--status", "STARTED", "--tag", "x",
		"--text", "claim", "--unresolved", "--creator", "worker:Iris", "--json")
	if err != nil {
		t.Fatal(err)
	}
	c := waitingCall3916(t, calls, "AgentTaskListProject")
	if c.Vars["projectRef"] != "task1" || c.Vars["tag"] != "x" || c.Vars["text"] != "claim" || c.Vars["unresolvedFindings"] != true || c.Vars["creator"] == nil {
		t.Fatalf("variables %v", c.Vars)
	}
	if got := jsonObject3916(t, out); got["total"] != 1.0 {
		t.Fatalf("output %s", out)
	}
}

func TestTaskListProjectRefusals3916(t *testing.T) {
	for _, tc := range []struct {
		code string
		exit int
	}{{"BAD_USER_INPUT", exitcode.Usage}, {"TASK_NOT_FOUND", exitcode.NotFound}} {
		r := taskResponses()
		r["AgentTaskListProject"] = `{"errors":[{"message":"server says no.","extensions":{"code":"` + tc.code + `"}}]}`
		_, _, err := runTeamTask(t, r, "team", "task", "list", "--project", "task1")
		if err == nil || exitCodeFor(err) != tc.exit || !strings.Contains(err.Error(), "server says no.") {
			t.Fatalf("%s: exit %d err %v", tc.code, exitCodeFor(err), err)
		}
	}
	for _, argv := range [][]string{{"--project", ""}, {"--project", "task1", "--team"}} {
		calls, _, err := runTeamTask(t, taskResponses(), append([]string{"team", "task", "list"}, argv...)...)
		if err == nil || exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
			t.Fatalf("%v: want a usage refusal before any request, got %v, calls %v", argv, err, *calls)
		}
	}
}

// The assignee is usually a worker: the mark's writes carry its session, or
// the server judges them as the person holding the name.
func TestTaskWaitingWritesAreTheWorkers3916(t *testing.T) {
	for op, argv := range map[string][]string{
		"AgentTaskSetWaiting":   {"set-waiting", "task2", "--reason", "r"},
		"AgentTaskClearWaiting": {"clear-waiting", "task2"},
	} {
		calls, _, err := runTeamTask(t, waitingResponses3916(), append([]string{"team", "task"}, argv...)...)
		if err != nil {
			t.Fatal(err)
		}
		if waitingCall3916(t, calls, op).Session == "" {
			t.Fatalf("%s carried no worker session", op)
		}
	}
}

// A null answer with no error is an unknown outcome, never a receipt.
func TestTaskWaitingNullAnswer3916(t *testing.T) {
	r := waitingResponses3916()
	r["AgentTaskSetWaiting"] = `{"data":{"setAgentTaskWaiting":null}}`
	_, out, err := runTeamTask(t, r, "team", "task", "set-waiting", "task2", "--reason", "r")
	if err == nil || !strings.Contains(err.Error(), "outcome is unknown") || strings.Contains(out, "✓") {
		t.Fatalf("out %q err %v", out, err)
	}
}

// --project takes a task ref like --parent: an explicit --app qualifies a bare handle.
func TestTaskListProjectQualifiesHandle3916(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListProject"] = `{"data":{"agentTasksPage":{"items":[],"total":0,"hasMore":false}}}`
	calls, _, err := runTeamTask(t, r, "team", "task", "list", "--app", "acme.com:eng-team", "--project", "AT1.2")
	if err != nil {
		t.Fatal(err)
	}
	if got := waitingCall3916(t, calls, "AgentTaskListProject").Vars["projectRef"]; got != "hrn:agenttask:acme.com:eng-team:AT1.2" {
		t.Fatalf("projectRef %v", got)
	}
}

// The --instruction ladder has the same three rungs.
func TestStallScheduleWaitingMaxInstructedOlderServer3916(t *testing.T) {
	old := strings.Replace(stallScheduleJSON, `"waitingMaxMinutes":1440,`, "", 1)
	r := stallResponses()
	r["TeamStallScheduleSetInstructedRelaunch"] = waitingSkew3916
	r["TeamStallScheduleSetInstructedNoWaiting"] = `{"data":{"setAgentTaskStallSchedule":` + old + `}}`
	argv := []string{"team", "stall-schedule", "set", "--instruction", "live-chat:opaque", "--json"}
	calls, out, err := runTeamTask(t, r, append(argv, "--relaunch-alarm-minutes", "5")...)
	if err != nil {
		t.Fatal(err)
	}
	waitingCall3916(t, calls, "TeamStallScheduleSetInstructedNoWaiting")
	if got := jsonObject3916(t, out); got["waitingMaxMinutes"] != nil || got["relaunchAlarmMinutes"] != 60.0 {
		t.Fatalf("output %s", out)
	}
	calls, _, err = runTeamTask(t, r, append(argv, "--waiting-max-minutes", "600")...)
	if err == nil || exitCodeFor(err) != exitcode.Unavailable {
		t.Fatalf("want an unavailable refusal, got %v", err)
	}
	for _, c := range *calls {
		if strings.HasSuffix(c.Op, "NoWaiting") {
			t.Fatalf("retried: %s", c.Op)
		}
	}
}

// A server with neither field rejects both at once: straight to the plain document.
func TestStallScheduleServerWithNeitherField3916(t *testing.T) {
	plain := strings.Replace(stallScheduleJSON, `"relaunchAlarmMinutes":60,"waitingMaxMinutes":1440,`, "", 1)
	r := stallResponses()
	r["TeamStallScheduleRelaunch"] = `{"errors":[` +
		`{"message":"Cannot query field \"relaunchAlarmMinutes\" on type \"AgentTaskStallSchedule\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},` +
		`{"message":"Cannot query field \"waitingMaxMinutes\" on type \"AgentTaskStallSchedule\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	r["TeamStallSchedule"] = `{"data":{"agentTaskStallSchedule":` + plain + `}}`
	_, out, err := runTeamTask(t, r, "team", "stall-schedule", "get", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonObject3916(t, out); got["waitingMaxMinutes"] != nil || got["relaunchAlarmMinutes"] != nil {
		t.Fatalf("output %s", out)
	}
}

func TestTaskWaitingOlderServer3916(t *testing.T) {
	r := taskResponses()
	r["AgentTaskSetWaiting"] = `{"errors":[{"message":"Cannot query field \"setAgentTaskWaiting\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	_, _, err := runTeamTask(t, r, "team", "task", "set-waiting", "task2", "--reason", "r")
	if err == nil || exitCodeFor(err) != exitcode.Usage {
		t.Fatalf("want exit 2, got %d %v", exitCodeFor(err), err)
	}
}

func TestTaskSetWaitingReceiptWithoutEnd3916(t *testing.T) {
	r := waitingResponses3916()
	r["AgentTaskSetWaiting"] = `{"data":{"setAgentTaskWaiting":` + waitingTask3916(`"waitingReason":null,"waitingUntil":null`) + `}}`
	_, out, err := runTeamTask(t, r, "team", "task", "set-waiting", "task2", "--reason", "r")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "no waiting mark") || !strings.Contains(out, "no end time") {
		t.Fatalf("receipt %q", out)
	}
}

// --after (#3986) composes with --project: the cursor is sent, never with an offset.
func TestTaskListProjectCursor3916(t *testing.T) {
	r := taskResponses()
	r["AgentTaskListProject"] = `{"data":{"agentTasksPage":{"items":[` + startedExternalIDTaskJSON + `],"total":2,"hasMore":true,"nextCursor":"c2"}}}`
	calls, out, err := runTeamTask(t, r, "team", "task", "list", "--project", "task1", "--after", "c1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	c := waitingCall3916(t, calls, "AgentTaskListProject")
	if _, offset := c.Vars["offset"]; offset || c.Vars["after"] != "c1" {
		t.Fatalf("variables %v", c.Vars)
	}
	if got := jsonObject3916(t, out); got["nextCursor"] != "c2" {
		t.Fatalf("output %s", out)
	}
}
