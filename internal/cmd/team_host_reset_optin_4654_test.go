package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// amalit-cli#4654 over amalit-server#9463 (#9407): `team host reset-opt-in <host-id> on|off`. The write is one
// setHostResetContext call with exactly {appRef, hostId, enabled}; the answer is printed as returned; a refusal keeps
// the server's code; nothing is read first and nothing else is switched on. No test here points at a real host.

func resetOptInResponses4654(enabled string) map[string]string {
	r := taskResponses()
	r["TeamHostResetOptIn"] = `{"data":{"setHostResetContext":{"hostId":"orca1","enabled":` + enabled + `}}}`
	r["TeamHostResetOptInInstructed"] = r["TeamHostResetOptIn"]
	return r
}

func TestTeamHostResetOptIn4654SendsExactlyTheInputAndPrintsTheAnswer(t *testing.T) {
	for _, tc := range []struct {
		word    string
		enabled bool
		text    string
	}{
		{"on", true, "✓ host orca1 reset opt-in is now on"},
		{"off", false, "✓ host orca1 reset opt-in is now off"},
	} {
		t.Run(tc.word, func(t *testing.T) {
			r := resetOptInResponses4654(map[bool]string{true: "true", false: "false"}[tc.enabled])
			calls, out, err := runTeamTask(t, r, "team", "host", "reset-opt-in", "orca1", tc.word)
			if err != nil {
				t.Fatal(err)
			}
			c := findCall(t, calls, "TeamHostResetOptIn")
			in, _ := c.Vars["input"].(map[string]any)
			if in["appRef"] != "capp100000000000000000000" || in["hostId"] != "orca1" || in["enabled"] != tc.enabled || len(in) != 3 {
				t.Fatalf("input = %v, want exactly {appRef, hostId, enabled=%v}", in, tc.enabled)
			}
			if _, has := c.Vars["instruction"]; has || c.Session != "" {
				t.Fatalf("a plain write carries no instruction and no worker session: %v %q", c.Vars, c.Session)
			}
			if !strings.Contains(out, tc.text) {
				t.Fatalf("text missing %q:\n%s", tc.text, out)
			}
			// Nothing is read first, and no other host operation runs.
			for _, o := range *calls {
				if strings.HasPrefix(o.Op, "TeamHost") && o.Op != "TeamHostResetOptIn" {
					t.Fatalf("an extra host call %s", o.Op)
				}
			}
		})
	}
}

// The printed value is the server's answer, not the request's: a server that answers the other value is shown as it said.
func TestTeamHostResetOptIn4654PrintsTheServersAnswerAndPinsTheJSONShape(t *testing.T) {
	_, out, err := runTeamTask(t, resetOptInResponses4654("false"), "team", "host", "reset-opt-in", "orca1", "on")
	if err != nil || !strings.Contains(out, "is now off") {
		t.Fatalf("the answer is what is printed: %v\n%s", err, out)
	}
	_, js, err := runTeamTask(t, resetOptInResponses4654("true"), "team", "host", "reset-opt-in", "orca1", "on", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(js), &got); err != nil || len(got) != 2 || got["hostId"] != "orca1" || got["enabled"] != true {
		t.Fatalf("json = %s (%v), want exactly {hostId, enabled}", js, err)
	}
}

func TestTeamHostResetOptIn4654InstructionIsPassedThroughAndNeverInvented(t *testing.T) {
	calls, _, err := runTeamTask(t, resetOptInResponses4654("true"), "team", "host", "reset-opt-in", "orca1", "on", "--instruction", "task:hrn:task:acme.com:eng:7")
	if err != nil {
		t.Fatal(err)
	}
	c := findCall(t, calls, "TeamHostResetOptInInstructed")
	if c.Session != "s-new" || c.Vars["instruction"] == nil {
		t.Fatalf("instructed write: session %q vars %v", c.Session, c.Vars)
	}
	for _, o := range *calls {
		if o.Op == "TeamHostResetOptIn" {
			t.Fatal("the plain document must not also be sent")
		}
	}
}

func TestTeamHostResetOptIn4654RefusalKeepsTheServersCodeAndIsNotRetried(t *testing.T) {
	r := resetOptInResponses4654("true")
	r["TeamHostResetOptIn"] = `{"errors":[{"message":"not yours to set.","extensions":{"code":"HOST_RESET_CONTEXT_NOT_PERMITTED"}}]}`
	calls, out, err := runTeamTask(t, r, "team", "host", "reset-opt-in", "orca1", "on")
	if err == nil || api.ServerCodeOf(err) != "HOST_RESET_CONTEXT_NOT_PERMITTED" {
		t.Fatalf("a refusal keeps the server's code unchanged: %v (code %q)", err, api.ServerCodeOf(err))
	}
	if !strings.Contains(err.Error(), "not yours to set") || strings.Contains(out, "is now") {
		t.Fatalf("the server's message is kept and nothing is claimed: %v / %q", err, out)
	}
	n := 0
	for _, o := range *calls {
		if o.Op == "TeamHostResetOptIn" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("a refusal is not retried: %d calls", n)
	}
}

func TestTeamHostResetOptIn4654OlderServerRefusesWithOneLine(t *testing.T) {
	r := resetOptInResponses4654("true")
	r["TeamHostResetOptIn"] = `{"errors":[{"message":"Cannot query field \"setHostResetContext\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	_, out, err := runTeamTask(t, r, "team", "host", "reset-opt-in", "orca1", "on")
	if err == nil || !strings.Contains(err.Error(), "this server does not have setHostResetContext") || strings.Contains(out, "is now") {
		t.Fatalf("older server: %v / %q", err, out)
	}
	// Not by prose: a different error that merely mentions the field is the server's own refusal, shown as it came.
	r["TeamHostResetOptIn"] = `{"errors":[{"message":"the setHostResetContext door is shut.","extensions":{"code":"HOST_RESET_CONTEXT_NOT_PERMITTED"}}]}`
	_, _, err = runTeamTask(t, r, "team", "host", "reset-opt-in", "orca1", "on")
	if err == nil || strings.Contains(err.Error(), "does not have") {
		t.Fatalf("prose must not read as an older server: %v", err)
	}
}

func TestTeamHostResetOptIn4654BadArgumentsAreRefusedBeforeAnyRequest(t *testing.T) {
	for _, argv := range [][]string{
		{"team", "host", "reset-opt-in", "orca1", "maybe"},
		{"team", "host", "reset-opt-in", "orca1", "true"},
		{"team", "host", "reset-opt-in", "orca1"},
		{"team", "host", "reset-opt-in", "bad host!", "on"},
	} {
		calls, _, err := runTeamTask(t, resetOptInResponses4654("true"), argv...)
		if err == nil || exitCodeFor(err) != exitcode.Usage {
			t.Fatalf("%v: %v", argv, err)
		}
		noCall2080(t, calls, "TeamHostResetOptIn", "TeamHostResetOptInInstructed")
	}
}

func TestTeamHostResetOptIn4654AnswerlessResponseIsAnUnknownOutcome(t *testing.T) {
	r := resetOptInResponses4654("true")
	r["TeamHostResetOptIn"] = `{"data":{"setHostResetContext":null}}`
	_, out, err := runTeamTask(t, r, "team", "host", "reset-opt-in", "orca1", "on")
	if err == nil || !strings.Contains(err.Error(), "outcome unknown") || strings.Contains(out, "is now") {
		t.Fatalf("no answer must not read as success: %v / %q", err, out)
	}
}

// cli#4664: a real older server (graphql 16.13.1 validate()) answers with the field error AND an Unknown type error
// per input type of the document, so two errors without --instruction and three with it.
func TestTeamHostResetOptIn4654RealOlderServerAnswerRefusesWithOneLine(t *testing.T) {
	typ := func(n string) string {
		return `{"message":"Unknown type \"` + n + `\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`
	}
	field := `{"message":"Cannot query field \"setHostResetContext\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`
	cases := map[string]struct {
		op, body string
		args     []string
	}{
		"two errors": {"TeamHostResetOptIn", `{"errors":[` + typ("SetHostResetContextInput") + `,` + field + `]}`, nil},
		"three errors": {"TeamHostResetOptInInstructed",
			`{"errors":[` + typ("SetHostResetContextInput") + `,` + typ("ActInstructionInput") + `,` + field + `]}`,
			[]string{"--instruction", "task:AT0.1"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := resetOptInResponses4654("true")
			r[c.op] = c.body
			args := append([]string{"team", "host", "reset-opt-in", "orca1", "on"}, c.args...)
			_, out, err := runTeamTask(t, r, args...)
			if err == nil || !strings.Contains(err.Error(), "this server does not have setHostResetContext") || strings.Contains(out, "is now") {
				t.Fatalf("older server: %v / %q", err, out)
			}
		})
	}
}

// cli#4667: an error that merely CONTAINS the field message is not the older-server answer. A strings.Contains check
// on "Cannot query field" would pass every case above; these pin that the command reads the parsed shape: the
// server's own code, or a resolver path, makes it an ordinary refusal, shown as it came.
func TestTeamHostResetOptIn4667AMessageThatOnlyContainsTheFieldTextIsAnOrdinaryError(t *testing.T) {
	const msg = `Cannot query field \"setHostResetContext\" on type \"Mutation\".`
	cases := map[string]string{
		"another code": `{"errors":[{"message":"` + msg + `","extensions":{"code":"HOST_RESET_CONTEXT_NOT_PERMITTED"}}]}`,
		"a resolver path": `{"errors":[{"message":"` + msg + `","path":["setHostResetContext"],` +
			`"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"contained in a longer message": `{"errors":[{"message":"the server said: ` + msg + `","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		"next to a real refusal": `{"errors":[{"message":"` + msg + `","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},` +
			`{"message":"denied","extensions":{"code":"AGENT_TEAM_HOST_NOT_PERMITTED"}}]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			r := resetOptInResponses4654("true")
			r["TeamHostResetOptIn"] = body
			_, out, err := runTeamTask(t, r, "team", "host", "reset-opt-in", "orca1", "on")
			if err == nil || strings.Contains(err.Error(), "this server does not have setHostResetContext") || strings.Contains(out, "is now") {
				t.Fatalf("not an older-server answer: %v / %q", err, out)
			}
		})
	}
}
