package cmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#3710 (hadron-server#6189, #6211): `team worker lifecycle <worker> [--set LONG_LIVED|SHORT_LIVED | --clear]`.
// The server requires the lifecycle field on every write and reads an explicit null as "follow the Agent".

const lifecycleReply3710 = `{"data":{"setWorkerLifecycle":{"workerId":"wkr1","lifecycleOverride":%s,"lifecycle":"%s","agentLifecycle":"%s"}}}`

func lifecycleWrite3710(t *testing.T, override, effective, agent string, argv ...string) (map[string]any, map[string]any, error) {
	t.Helper()
	reply := fmt.Sprintf(lifecycleReply3710, override, effective, agent)
	calls, out, err := runTeamTask(t, map[string]string{"SetWorkerLifecycle": reply}, append([]string{"team", "worker", "lifecycle", "Iris"}, argv...)...)
	if err != nil {
		return nil, nil, err
	}
	writes := callsFor(calls, "SetWorkerLifecycle")
	if len(writes) != 1 {
		t.Fatalf("writes: %+v", *calls)
	}
	if writes[0].Session != "" {
		t.Fatalf("an uninstructed write carried the worker session: %+v", writes[0])
	}
	var dto map[string]any
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	return writes[0].Vars, dto, nil
}

func TestWorkerLifecycleSetSendsTheValue3710(t *testing.T) {
	for _, v := range []string{"SHORT_LIVED", "LONG_LIVED"} {
		vars, dto, err := lifecycleWrite3710(t, `"`+v+`"`, v, "LONG_LIVED", "--set", v, "--json")
		if err != nil {
			t.Fatal(err)
		}
		input := vars["input"].(map[string]any)
		if input["worker"] != "Iris" || input["lifecycle"] != v || input["appRef"] != "capp100000000000000000000" {
			t.Errorf("%s: input %v", v, input)
		}
		if _, ok := vars["instruction"]; ok {
			t.Errorf("an uninstructed write sent an instruction: %v", vars)
		}
		if dto["workerId"] != "wkr1" || dto["lifecycleOverride"] != v || dto["lifecycle"] != v || dto["agentLifecycle"] != "LONG_LIVED" || len(dto) != 4 {
			t.Errorf("%s: dto %v", v, dto)
		}
	}
}

// The field is required on the server and never omitted: --clear is an explicit null, not a missing key.
func TestWorkerLifecycleClearSendsAnExplicitNull3710(t *testing.T) {
	vars, dto, err := lifecycleWrite3710(t, `null`, "LONG_LIVED", "LONG_LIVED", "--clear", "--json")
	if err != nil {
		t.Fatal(err)
	}
	input := vars["input"].(map[string]any)
	v, present := input["lifecycle"]
	if !present || v != nil {
		t.Fatalf("clear must send lifecycle: null, got present=%v value=%v (%v)", present, v, input)
	}
	if o, ok := dto["lifecycleOverride"]; !ok || o != nil || dto["lifecycle"] != "LONG_LIVED" {
		t.Errorf("dto %v", dto)
	}
}

func TestWorkerLifecycleShowReadsAndWritesNothing3710(t *testing.T) {
	for _, tc := range []struct {
		name, worker string
		want         map[string]any
	}{
		{"own", `{"id":"wkr1","lifecycleOverride":"SHORT_LIVED","agent":{"lifecycle":"LONG_LIVED"}}`,
			map[string]any{"workerId": "wkr1", "lifecycleOverride": "SHORT_LIVED", "agentLifecycle": "LONG_LIVED", "lifecycle": "SHORT_LIVED"}},
		// A null override is "follows its Agent" OR "not visible to you" (working state is masked): the effective value is not guessed.
		{"null-override", `{"id":"wkr1","lifecycleOverride":null,"agent":{"lifecycle":"LONG_LIVED"}}`,
			map[string]any{"workerId": "wkr1", "lifecycleOverride": nil, "agentLifecycle": "LONG_LIVED", "lifecycle": nil}},
		{"agent-hidden", `{"id":"wkr1","lifecycleOverride":null,"agent":null}`,
			map[string]any{"workerId": "wkr1", "lifecycleOverride": nil, "agentLifecycle": nil, "lifecycle": nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, out, err := runTeamTask(t, map[string]string{"GetWorkerLifecycle": `{"data":{"worker":` + tc.worker + `}}`}, "team", "worker", "lifecycle", "Iris", "--json")
			if err != nil {
				t.Fatal(err)
			}
			if len(callsFor(calls, "SetWorkerLifecycle")) != 0 || len(callsFor(calls, "GetWorkerLifecycle")) != 1 {
				t.Fatalf("a show must read once and write nothing: %+v", *calls)
			}
			for _, c := range *calls {
				if c.Session != "" {
					t.Fatalf("a read carried the worker session: %+v", c)
				}
			}
			var dto map[string]any
			if err := json.Unmarshal([]byte(out), &dto); err != nil {
				t.Fatal(err)
			}
			if len(dto) != len(tc.want) {
				t.Fatalf("keys: %v", dto)
			}
			for k, w := range tc.want {
				if v, ok := dto[k]; !ok || v != w {
					t.Errorf("%s: got %v (present %v), want %v", k, v, ok, w)
				}
			}
		})
	}
}

func TestWorkerLifecycleTextNamesWhoseValueItIs3710(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{"TeamAppIdentity": teamAppIdentityJSON, "GetWorkerLifecycle": `{"data":{"worker":{"id":"wkr1","lifecycleOverride":null,"agent":{"lifecycle":"LONG_LIVED"}}}}`}, "team", "worker", "lifecycle", "Iris")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"worker: wkr1", "own lifecycle: none (follows its Agent), or not visible to you", "agent lifecycle: LONG_LIVED", "effective lifecycle: unknown"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	// After a write the server's answer is authoritative, so a null override reads as "none" and the effective value is shown.
	_, out, err = runTeamTask(t, map[string]string{"TeamAppIdentity": teamAppIdentityJSON, "SetWorkerLifecycle": `{"data":{"setWorkerLifecycle":{"workerId":"wkr1","lifecycleOverride":null,"lifecycle":"LONG_LIVED","agentLifecycle":"LONG_LIVED"}}}`}, "team", "worker", "lifecycle", "Iris", "--clear")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"own lifecycle: none (follows its Agent)", "effective lifecycle: LONG_LIVED"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "not visible") {
		t.Errorf("a write's answer is authoritative, nothing is hidden:\n%s", out)
	}
}

func TestWorkerLifecycleUsageIsRefusedBeforeAnyRequest3710(t *testing.T) {
	for _, argv := range [][]string{
		{"--set", "SHORT_LIVED", "--clear"},
		{"--set", "FOREVER"},
		{"--set", ""},
		{"--clear=false"},
		{"--instruction", "task:x"},
	} {
		calls, out, err := runTeamTask(t, map[string]string{}, append([]string{"team", "worker", "lifecycle", "Iris"}, argv...)...)
		if exitCodeFor(err) != exitcode.Usage || out != "" || len(*calls) != 0 {
			t.Errorf("%v: err %v out %q calls %v", argv, err, out, *calls)
		}
	}
	calls, _, err := runTeamTask(t, map[string]string{}, "team", "worker", "lifecycle", " ", "--clear")
	if exitCodeFor(err) != exitcode.Usage || len(*calls) != 0 {
		t.Errorf("empty worker: %v %v", err, *calls)
	}
}

// A lower-case value is the caller's spelling of the enum, not a different one.
func TestWorkerLifecycleAcceptsEitherCase3710(t *testing.T) {
	vars, _, err := lifecycleWrite3710(t, `"SHORT_LIVED"`, "SHORT_LIVED", "LONG_LIVED", "--set", "short_lived", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if got := vars["input"].(map[string]any)["lifecycle"]; got != "SHORT_LIVED" {
		t.Errorf("sent %v", got)
	}
}

func TestWorkerLifecycleRefusalsKeepTheirExitCodes3710(t *testing.T) {
	for code, want := range map[string]int{
		"WORKER_LIFECYCLE_NOT_PERMITTED": exitcode.Forbidden,
		"WORKER_NOT_FOUND":               exitcode.NotFound,
		"WORKER_RETIRED":                 exitcode.Conflict,
		"BAD_USER_INPUT":                 exitcode.Usage,
	} {
		t.Run(code, func(t *testing.T) {
			calls, out, err := runTeamTask(t, map[string]string{"SetWorkerLifecycle": `{"errors":[{"message":"refused","extensions":{"code":"` + code + `"}}]}`}, "team", "worker", "lifecycle", "Iris", "--set", "SHORT_LIVED", "--json")
			if exitCodeFor(err) != want || out != "" || len(callsFor(calls, "SetWorkerLifecycle")) != 1 {
				t.Fatalf("%v %q %+v", err, out, *calls)
			}
		})
	}
}

func TestWorkerLifecycleShowOfAnUnknownWorkerIsNotFound3710(t *testing.T) {
	_, out, err := runTeamTask(t, map[string]string{"GetWorkerLifecycle": `{"data":{"worker":null}}`}, "team", "worker", "lifecycle", "Iris", "--json")
	if exitCodeFor(err) != exitcode.NotFound || out != "" {
		t.Fatalf("%v %q", err, out)
	}
}

// A server before hadron-server#7976 refuses the field by validation: the write and the read each say so and nothing else changes.
func TestWorkerLifecycleAgainstAServerWithoutTheField3710(t *testing.T) {
	validation := func(msg string) string {
		return `{"errors":[{"message":"` + msg + `","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	}
	for _, tc := range []struct {
		op, msg string
		argv    []string
	}{
		{"SetWorkerLifecycle", `Cannot query field \"setWorkerLifecycle\" on type \"Mutation\".`, []string{"--set", "SHORT_LIVED"}},
		{"GetWorkerLifecycle", `Cannot query field \"lifecycleOverride\" on type \"Worker\".`, nil},
	} {
		t.Run(tc.op, func(t *testing.T) {
			calls, out, err := runTeamTask(t, map[string]string{tc.op: validation(tc.msg)}, append([]string{"team", "worker", "lifecycle", "Iris"}, tc.argv...)...)
			if exitCodeFor(err) != exitcode.Usage || out != "" || err == nil || !strings.Contains(err.Error(), "server") {
				t.Fatalf("%v %q", err, out)
			}
			// One request: no retry, and no second operation behind the refusal.
			if len(*calls) != 1 || (*calls)[0].Op != tc.op {
				t.Fatalf("requests %+v", *calls)
			}
		})
	}
}

func TestWorkerLifecycleHelpSaysWhatItGoverns3710(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "worker", "lifecycle", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	h := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"whether the worker runs",
		"context cap and reset-after-task still follow the Agent",
		"starts, stops and ends nothing",
		"--clear",
		"8 not permitted",
	} {
		if !strings.Contains(h, want) {
			t.Errorf("help lacks %q:\n%s", want, out.String())
		}
	}
}

// The instructed door is leave-alone's: the worker session is attached only while the binding is this server's, a
// direct reference does not inherit the binding's App, and a foreign binding sends the write as the person.
func TestWorkerLifecycleInstructedWriteFollowsTheBinding3710(t *testing.T) {
	reply := fmt.Sprintf(lifecycleReply3710, `"SHORT_LIVED"`, "SHORT_LIVED", "LONG_LIVED")
	for _, foreign := range []bool{true, false} {
		t.Run(fmt.Sprint("foreign=", foreign), func(t *testing.T) {
			o := run1592{bound: true, response: map[string]string{"SetWorkerLifecycle": reply}}
			if foreign {
				o.mutate = func(b map[string]any) { b["server"] = "https://foreign.invalid" }
			}
			calls, r := o.exec(t, "team", "worker", "lifecycle", irisURN1592, "--set", "SHORT_LIVED", "--instruction", "task:one", "--app", otherApp1594, "--json")
			if r.err != nil {
				t.Fatalf("%v %s", r.err, r.errOut)
			}
			ops := callsFor(calls, "SetWorkerLifecycle")
			if len(ops) != 1 {
				t.Fatal(*calls)
			}
			want := "s-new"
			if foreign {
				want = ""
			}
			if ops[0].Session != want {
				t.Fatalf("session=%q want=%q", ops[0].Session, want)
			}
			input := ops[0].Vars["input"].(map[string]any)
			if _, ok := input["appRef"]; ok {
				t.Fatalf("a direct reference inherited an App: %v", input)
			}
			if ops[0].Vars["instruction"] == nil {
				t.Fatalf("the instruction was not sent: %v", ops[0].Vars)
			}
		})
	}
}
