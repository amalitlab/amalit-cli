package cmd

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#4407 (hadron-server#8214), PR B: `team worker limit <worker> <n> | --clear`. The server requires
// openTaskLimit in the input (an omitted field is BAD_USER_INPUT, null clears), so the wire variable is ALWAYS
// present: the number, or an explicit null for --clear. The CLI checks only "exactly one of the two" and that the
// number is a whole number; the range and who may are the server's.

func limitResponses4407(own string) map[string]string {
	r := responses1594()
	body := `{"data":{"setWorkerOpenTaskLimit":{"workerId":"wkr1","agentOpenTaskLimit":5,"openTaskLimit":3,"workerOpenTaskLimit":` + own + `}}}`
	r["SetWorkerOpenTaskLimit"] = body
	r["SetWorkerOpenTaskLimitInstructed"] = body
	return r
}

func limitArgs4407(extra ...string) []string {
	return append([]string{"team", "worker", "limit", irisURN1592}, extra...)
}

func TestWorkerLimitSetsANumberWithTheFieldAlwaysOnTheWire4407(t *testing.T) {
	calls, r := run1594(run1592{response: limitResponses4407("3")}).exec(t, limitArgs4407("3")...)
	if r.err != nil {
		t.Fatal(r.err)
	}
	got := writes1592(calls, "SetWorkerOpenTaskLimit", "SetWorkerOpenTaskLimitInstructed")
	if len(got) != 1 || got[0].Op != "SetWorkerOpenTaskLimit" {
		t.Fatalf("writes %+v", got)
	}
	if want := (map[string]any{"worker": "wkr1", "openTaskLimit": float64(3)}); !reflect.DeepEqual(got[0].Vars, want) {
		t.Fatalf("variables = %#v, want exactly %#v", got[0].Vars, want)
	}
	if !strings.Contains(r.out, "own 3, agent 5, applies 3") {
		t.Errorf("receipt shows what the server returned:\n%s", r.out)
	}
}

// --clear sends an explicit null: the key must be PRESENT with a null value, never omitted.
func TestWorkerLimitClearSendsAnExplicitNull4407(t *testing.T) {
	calls, r := run1594(run1592{response: limitResponses4407("null")}).exec(t, limitArgs4407("--clear")...)
	if r.err != nil {
		t.Fatal(r.err)
	}
	got := writes1592(calls, "SetWorkerOpenTaskLimit")
	if len(got) != 1 {
		t.Fatalf("writes %+v", got)
	}
	var vars map[string]json.RawMessage
	if err := json.Unmarshal(got[0].RawVars, &vars); err != nil {
		t.Fatal(err)
	}
	if v, ok := vars["openTaskLimit"]; !ok || string(v) != "null" {
		t.Fatalf("--clear must send openTaskLimit: null, got %s", got[0].RawVars)
	}
	// The fixture answers openTaskLimit 3 (the limit that applies) whatever was sent; what is pinned is the dash
	// for the cleared own limit next to the server's own numbers.
	if !strings.Contains(r.out, "own -, agent 5, applies 3") {
		t.Errorf("a cleared limit prints a dash:\n%s", r.out)
	}
}

func TestWorkerLimitJSONIsTheServersFields4407(t *testing.T) {
	_, r := run1594(run1592{response: limitResponses4407("null")}).exec(t, limitArgs4407("--clear", "--json")...)
	if r.err != nil {
		t.Fatal(r.err)
	}
	var dto map[string]any
	if err := json.Unmarshal([]byte(r.out), &dto); err != nil {
		t.Fatalf("%v\n%s", err, r.out)
	}
	want := map[string]any{"workerId": "wkr1", "agentOpenTaskLimit": float64(5), "openTaskLimit": float64(3), "workerOpenTaskLimit": nil}
	if !reflect.DeepEqual(dto, want) {
		t.Fatalf("got %#v want %#v", dto, want)
	}
}

// Exactly one of a number or --clear; a bad number; each is a usage error before ANY request, lookup included.
func TestWorkerLimitNeedsExactlyOneOfNumberOrClear4407(t *testing.T) {
	for name, args := range map[string][]string{
		"neither":      limitArgs4407(),
		"both":         limitArgs4407("3", "--clear"),
		"not a number": limitArgs4407("many"),
		"a fraction":   limitArgs4407("2.5"),
		"blank":        limitArgs4407(""),
		"too large":    limitArgs4407("99999999999"),
	} {
		t.Run(name, func(t *testing.T) {
			calls, r := run1594(run1592{response: limitResponses4407("3")}).exec(t, args...)
			if r.err == nil || exitCodeFor(r.err) != exitcode.Usage {
				t.Fatalf("want a usage error, got %v", r.err)
			}
			if len(*calls) != 0 {
				t.Errorf("%d requests went out before the refusal: %+v", len(*calls), *calls)
			}
		})
	}
}

// No client-side range: zero, a negative (after --) and a huge-but-sendable number go to the server as typed.
func TestWorkerLimitSendsWhateverNumberItIsGivenAndTheServerJudges4407(t *testing.T) {
	const refused = `{"errors":[{"message":"openTaskLimit must be 1 to the agent limit","extensions":{"code":"BAD_USER_INPUT"}}]}`
	for typed, want := range map[string]float64{"0": 0, "101": 101, "2147483647": 2147483647} {
		t.Run(typed, func(t *testing.T) {
			resp := limitResponses4407("3")
			resp["SetWorkerOpenTaskLimit"] = refused
			calls, r := run1594(run1592{response: resp}).exec(t, limitArgs4407(typed)...)
			if r.err == nil || !strings.Contains(r.err.Error(), "openTaskLimit must be 1 to the agent limit") || exitCodeFor(r.err) != exitcode.Usage {
				t.Fatalf("the server's refusal must reach the user with exit 2: %v", r.err)
			}
			if got := writes1592(calls, "SetWorkerOpenTaskLimit"); len(got) != 1 || got[0].Vars["openTaskLimit"] != want {
				t.Fatalf("%s must be sent as typed: %+v", typed, got)
			}
		})
	}
	resp := limitResponses4407("3")
	resp["SetWorkerOpenTaskLimit"] = refused
	calls, r := run1594(run1592{response: resp}).exec(t, limitArgs4407("--", "-4")...)
	if r.err == nil {
		t.Fatal("the server refuses -4")
	}
	if got := writes1592(calls, "SetWorkerOpenTaskLimit"); len(got) != 1 || got[0].Vars["openTaskLimit"] != float64(-4) {
		t.Fatalf("a negative number is sent as typed: %+v", got)
	}
}

// With --instruction the instructed document goes out, carrying the claim and the same always-present limit.
func TestWorkerLimitInstructionUsesTheInstructedDocument4407(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want any
	}{{limitArgs4407("2", "--instruction", instrTask1592), float64(2)}, {limitArgs4407("--clear", "--instruction", instrTask1592), nil}} {
		calls, r := run1594(run1592{response: limitResponses4407("2")}).exec(t, tc.args...)
		if r.err != nil {
			t.Fatal(r.err)
		}
		got := writes1592(calls, "SetWorkerOpenTaskLimit", "SetWorkerOpenTaskLimitInstructed")
		if len(got) != 1 || got[0].Op != "SetWorkerOpenTaskLimitInstructed" {
			t.Fatalf("writes %+v", got)
		}
		v, present := got[0].Vars["openTaskLimit"]
		if !present || v != tc.want {
			t.Errorf("openTaskLimit = %v (present %v), want %v", v, present, tc.want)
		}
		if _, ok := got[0].Vars["instruction"]; !ok || !strings.Contains(got[0].Query, "instruction: $instruction") {
			t.Errorf("the claim must ride the write: %s", got[0].Query)
		}
	}
	_, r := run1594(run1592{response: limitResponses4407("2")}).exec(t, limitArgs4407("2", "--instruction", "nonsense")...)
	if r.err == nil || exitCodeFor(r.err) != exitcode.Usage {
		t.Errorf("a bad --instruction is a usage error: %v", r.err)
	}
}

func TestWorkerLimitRefusalsKeepTheirCodeAndExit4407(t *testing.T) {
	for code, exit := range map[string]int{"WORKER_OPEN_TASK_LIMIT_NOT_PERMITTED": exitcode.Forbidden, "WORKER_NOT_FOUND": exitcode.NotFound} {
		t.Run(code, func(t *testing.T) {
			resp := limitResponses4407("3")
			resp["SetWorkerOpenTaskLimit"] = `{"errors":[{"message":"refused","extensions":{"code":"` + code + `"}}]}`
			_, r := run1594(run1592{response: resp}).exec(t, limitArgs4407("3")...)
			if r.err == nil || exitCodeFor(r.err) != exit {
				t.Fatalf("%s must exit %d: %v", code, exit, r.err)
			}
		})
	}
}

func TestWorkerLimitOnAServerBeforeTheWriteNamesTheDate4407(t *testing.T) {
	resp := limitResponses4407("3")
	resp["SetWorkerOpenTaskLimit"] = `{"errors":[{"message":"Cannot query field \"setWorkerOpenTaskLimit\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	_, r := run1594(run1592{response: resp}).exec(t, limitArgs4407("3")...)
	if r.err == nil || exitCodeFor(r.err) != exitcode.Usage || !strings.Contains(r.err.Error(), api.TaskWeightServerFloor) {
		t.Fatalf("want a usage refusal naming %s: %v", api.TaskWeightServerFloor, r.err)
	}
}

func TestWorkerLimitHelpStatesNoLimitAsLaw4407(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "worker", "limit", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := flat(out.String())
	for _, banned := range []string{"1 to 100", "1 and 100", "lower-only", "only lower", "can only"} {
		if strings.Contains(help, banned) {
			t.Errorf("help states a server limit as law (%q)", banned)
		}
	}
	for _, want := range []string{"exactly one", "--clear", "--instruction", "Needs server " + api.TaskWeightServerFloor + " or later"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}

// A NAME resolves within --app and the write names the resolved worker's id on the wire.
func TestWorkerLimitResolvesANameWithinTheApp4407(t *testing.T) {
	calls, r := run1594(run1592{response: limitResponses4407("3")}).exec(t, "team", "worker", "limit", "Iris", "3", "--app", alias1594)
	if r.err != nil {
		t.Fatal(r.err)
	}
	got := writes1592(calls, "SetWorkerOpenTaskLimit")
	if len(got) != 1 || got[0].Vars["worker"] != "wkr1" {
		t.Fatalf("the write must name the resolved worker's id: %+v", got)
	}
}
