package cmd

// cli#3670: `amalit team task reject` over rejectAgentTask (hadron-server#6054,
// cor:agt:050:02): the assignee refuses a pending or started task back to its
// owner. The task is parked unassigned in the backlog and is not matched.

import (
	"encoding/json"
	"strings"
	"testing"
)

func rejectResponses3670(rejection string) map[string]string {
	r := taskResponses()
	body := strings.Replace(backlogTaskFieldsJSON, `"tags":[],`, `"tags":[],"rejection":`+rejection+`,`, 1)
	r["AgentTaskReject"] = `{"data":{"rejectAgentTask":` + body + `}}`
	return r
}

const rejection3670 = `{"code":"OUT_OF_SCOPE","text":"not a CLI change","rejectedAt":"2026-12-21T05:00:00Z"}`

func TestTaskRejectSendsCodeAndOptionalText3670(t *testing.T) {
	calls, out, err := runTeamTask(t, rejectResponses3670(rejection3670), "team", "task", "reject", "AT0.7", "--code", "out-of-scope", "--text", "not a CLI change")
	if err != nil {
		t.Fatal(err)
	}
	c := sentOp1520(t, calls, "AgentTaskReject")
	if c.Vars["taskRef"] != "AT0.7" {
		t.Fatalf("taskRef = %v", c.Vars["taskRef"])
	}
	if b, _ := json.Marshal(c.Vars["reason"]); string(b) != `{"code":"OUT_OF_SCOPE","text":"not a CLI change"}` {
		t.Fatalf("reason = %s", b)
	}
	if c.Session != "s-new" {
		t.Fatalf("not attributed to the bound session: %q", c.Session)
	}
	if !strings.Contains(out, "rejected task") || !strings.Contains(out, "BACKLOG") ||
		!strings.Contains(out, "Rejected: OUT_OF_SCOPE at 2026-12-21T05:00:00Z: not a CLI change") {
		t.Fatalf("receipt: %q", out)
	}
}

// Either case and either separator; no --text leaves the key out, never null.
func TestTaskRejectCodeSpellingsAndNoText3670(t *testing.T) {
	for in, want := range map[string]string{"missing-input": "MISSING_INPUT", "CANNOT_DO": "CANNOT_DO", "Refused": "REFUSED", "out_of_scope": "OUT_OF_SCOPE", "duplicate": "DUPLICATE"} {
		calls, _, err := runTeamTask(t, rejectResponses3670(`{"code":"`+want+`","text":null,"rejectedAt":"2026-12-21T05:00:00Z"}`), "team", "task", "reject", "AT0.7", "--code", in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		b, _ := json.Marshal(sentOp1520(t, calls, "AgentTaskReject").Vars["reason"])
		if string(b) != `{"code":"`+want+`"}` {
			t.Fatalf("%s: reason = %s", in, b)
		}
	}
}

func TestTaskRejectRefusedBeforeAnyCall3670(t *testing.T) {
	for _, argv := range [][]string{
		{"team", "task", "reject", "AT0.7"},
		{"team", "task", "reject", "AT0.7", "--code", ""},
		{"team", "task", "reject", "AT0.7", "--code", "nope"},
		{"team", "task", "reject"},
	} {
		calls, _, err := runTeamTask(t, rejectResponses3670(`null`), argv...)
		if err == nil || exitCodeFor(err) != 2 {
			t.Fatalf("%v: want usage exit, got %v", argv, err)
		}
		for _, c := range *calls {
			if c.Op == "AgentTaskReject" {
				t.Fatalf("%v: a request was sent", argv)
			}
		}
	}
}

// The server's typed refusals print unchanged, with the code, and nothing of a
// task reaches stdout. A text over the limit is the server's to refuse.
func TestTaskRejectRefusalMatrix3670(t *testing.T) {
	for _, tc := range []struct {
		code string
		want int
	}{{"TASK_NOT_FOUND", 4}, {"TASK_NOT_ASSIGNEE", 8}, {"TASK_ENDED", 5}, {"APP_UNINSTALLED", 5}, {"BAD_USER_INPUT", 2}, {"SESSION_NOT_BOUND", 2}} {
		for _, asJSON := range []bool{false, true} {
			argv := []string{"team", "task", "reject", "AT0.7", "--code", "refused", "--text", strings.Repeat("x", 2001)}
			if asJSON {
				argv = append(argv, "--json")
			}
			calls, out, err := runTeamTask(t, map[string]string{
				"AgentTaskReject": `{"errors":[{"message":"Refused by server.","extensions":{"code":"` + tc.code + `"}}]}`,
			}, argv...)
			if err == nil || exitCodeFor(err) != tc.want {
				t.Fatalf("%s: exit = %v, want %d", tc.code, err, tc.want)
			}
			// The task codes lead the message; the two session/App codes keep the server's words and their exit class.
			prefixed := strings.HasPrefix(tc.code, "TASK_") || tc.code == "BAD_USER_INPUT"
			if !strings.Contains(err.Error(), "Refused by server") || (prefixed && !strings.Contains(err.Error(), tc.code)) {
				t.Fatalf("%s: refusal not printed as the server gave it: %v", tc.code, err)
			}
			if strings.Contains(out, "rejected task") || strings.Contains(out, `"rejection"`) {
				t.Fatalf("%s: partial task on stdout: %q", tc.code, out)
			}
			// The CLI does not pre-judge the length: the long text was sent.
			if b, _ := json.Marshal(sentOp1520(t, calls, "AgentTaskReject").Vars["reason"]); !strings.Contains(string(b), strings.Repeat("x", 2001)) {
				t.Fatalf("%s: the text was altered or withheld", tc.code)
			}
		}
	}
}

func TestTaskRejectJSON3670(t *testing.T) {
	_, out, err := runTeamTask(t, rejectResponses3670(rejection3670), "team", "task", "reject", "AT0.7", "--code", "out-of-scope", "--text", "not a CLI change", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Status    string `json:"status"`
		Assignee  any    `json:"assignee"`
		Rejection *struct {
			Code       string  `json:"code"`
			Text       *string `json:"text"`
			RejectedAt string  `json:"rejectedAt"`
		} `json:"rejection"`
		Warnings []any `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got.Status != "BACKLOG" || got.Assignee != nil || got.Rejection == nil ||
		got.Rejection.Code != "OUT_OF_SCOPE" || got.Rejection.Text == nil || *got.Rejection.Text != "not a CLI change" ||
		got.Rejection.RejectedAt != "2026-12-21T05:00:00Z" || got.Warnings == nil {
		t.Fatalf("json: %s", out)
	}
}

// The help tells reject from hand-back on the three points of cor:agt:050:02,
// and hand-back points the other way; hand-back's own behaviour is unchanged.
func TestTaskRejectHelpTellsTheTwoVerbsApart3670(t *testing.T) {
	flat := func(verb string) string {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"team", "task", verb, "--help"})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return strings.ToLower(strings.Join(strings.Fields(out.String()), " "))
	}
	reject, handBack := flat("reject"), flat("hand-back")
	for _, want := range []string{"backlog", "no assignee", "not matched", "not excluded", "pending or a started", "hand-back", "--text is optional"} {
		if !strings.Contains(reject, want) {
			t.Errorf("reject help lacks %q", want)
		}
	}
	for _, want := range []string{"team task reject", "excluded", "only a started"} {
		if !strings.Contains(handBack, want) {
			t.Errorf("hand-back help lacks %q", want)
		}
	}
}

// rejectResponses3670Plain is the table-driven shape the shared 1182 matrix
// takes: the reject answer carries a rejection.
func rejectResponses3670Plain() map[string]string { return rejectResponses3670(rejection3670) }

// A pending task answers as a parked one, a null rejection prints no line, and
// a control-laden text is made one-line and control-free in the human view.
func TestTaskRejectPendingNullRejectionAndUnsafeText3670(t *testing.T) {
	_, out, err := runTeamTask(t, rejectResponses3670(`null`), "team", "task", "reject", "AT0.7", "--code", "refused")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "rejected task") || strings.Contains(out, "Rejected:") {
		t.Fatalf("null rejection: %q", out)
	}
	_, out, err = runTeamTask(t, rejectResponses3670(`{"code":"REFUSED","text":"a\u001b[31mred\nline","rejectedAt":"2026-12-21T05:00:00Z"}`), "team", "task", "reject", "AT0.7", "--code", "refused")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out, "\x1b") || strings.Count(out, "Rejected:") != 1 || strings.Contains(out, "red\nline") {
		t.Fatalf("unsafe text reached the terminal: %q", out)
	}
}

// A server that answers null without an error is not a rejection to report.
func TestTaskRejectNullAnswerIsAnError3670(t *testing.T) {
	r := taskResponses()
	r["AgentTaskReject"] = `{"data":{"rejectAgentTask":null}}`
	_, out, err := runTeamTask(t, r, "team", "task", "reject", "AT0.7", "--code", "refused")
	if err == nil {
		t.Fatalf("want an error, got %q", out)
	}
	if strings.Contains(out, "rejected task") {
		t.Fatalf("reported a rejection: %q", out)
	}
}
