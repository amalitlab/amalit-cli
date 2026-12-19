package cmd

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#3894 (hadron-server#6500, cor:agt:060:05): agent create and update set
// Agent.waitingTaskWeight and agent get shows it. Vera's four deltas are the acceptance:
// the server's code on a refusal, the number sent as typed, one mutation with the limit and
// an old server told clearly, and the load preview worded "room" (see the worker-load tests).

func agentWithWeight3894(weight string) string {
	return strings.Replace(agentJSON, `"usesTasks":true,`, `"usesTasks":true,"openTaskLimit":2,"mayEditAnyTask":false,"waitingTaskWeight":`+weight+`,`, 1)
}

type weightWrite3894 struct {
	op, field string
	argv      []string
}

func weightWrites3894() map[string]weightWrite3894 {
	return map[string]weightWrite3894{
		"create": {"CreateAgentWithWaitingTaskWeight", "createAgent", []string{"agent", "create", "--name", "Engineer"}},
		"update": {"UpdateAgentWithWaitingTaskWeight", "updateAgent", []string{"agent", "update", "agt1"}},
	}
}

// Kills: flag dropped on create or update; receipt without the returned weight.
func TestAgentCreateUpdateSetTheWaitingTaskWeight3894(t *testing.T) {
	for name, w := range weightWrites3894() {
		t.Run(name, func(t *testing.T) {
			argv := append(append([]string{}, w.argv...), "--waiting-task-weight", "0.25")
			resp := map[string]string{w.op: `{"data":{"` + w.field + `":` + agentWithWeight3894("0.25") + `}}`}
			calls, out, err := runTeamTask(t, resp, argv...)
			if err != nil {
				t.Fatal(err)
			}
			if c := findCall(t, calls, w.op); c.Vars["waitingTaskWeight"] != 0.25 {
				t.Fatalf("waitingTaskWeight on the wire: %s", c.RawVars)
			}
			if !strings.Contains(out, "  waiting task weight: 0.25\n") {
				t.Fatalf("the receipt must show the returned weight:\n%s", out)
			}
			_, jout, err := runTeamTask(t, resp, append(argv, "--json")...)
			if err != nil || !strings.Contains(jout, `"waitingTaskWeight": 0.25`) {
				t.Fatalf("--json receipt: %v\n%s", err, jout)
			}
		})
	}
}

// Delta 2. Kills: a CLI range check, rounding or decimals check. 0, 0.05, 0.255 and 1.01 all go
// to the server exactly as typed and the server's BAD_USER_INPUT comes back as exit 2 with its
// code kept.
func TestAgentWaitingTaskWeightIsSentAsTypedAndTheServerJudges3894(t *testing.T) {
	const refused = `{"errors":[{"message":"waitingTaskWeight must be from 0.1 to 1 with at most two decimal places","extensions":{"code":"BAD_USER_INPUT"}}]}`
	for name, w := range weightWrites3894() {
		for typed, want := range map[string]float64{"0": 0, "0.05": 0.05, "0.255": 0.255, "1.01": 1.01, "-1": -1, "100": 100} {
			t.Run(name+" "+typed, func(t *testing.T) {
				argv := append(append([]string{}, w.argv...), "--waiting-task-weight="+typed)
				calls, _, err := runTeamTask(t, map[string]string{w.op: refused}, argv...)
				if err == nil || !strings.Contains(err.Error(), "waitingTaskWeight must be from 0.1 to 1") {
					t.Fatalf("the server's refusal text must reach the user: %v", err)
				}
				if got := exitCodeFor(err); got != exitcode.Usage {
					t.Fatalf("BAD_USER_INPUT must exit %d, got %d", exitcode.Usage, got)
				}
				var coded interface{ ServerCode() string }
				if !errors.As(err, &coded) || coded.ServerCode() != "BAD_USER_INPUT" {
					t.Fatalf("the server's code must survive for --json error.serverCode: %v", err)
				}
				if v, ok := findCall(t, calls, w.op).Vars["waitingTaskWeight"]; !ok || v != want {
					t.Fatalf("%s must be sent as %v, got %v (present=%v)", typed, want, v, ok)
				}
			})
		}
	}
}

// Delta 2. Kills: an omitted flag sending the default. Without the flag the base document is
// used and nothing about the weight is on the wire or in the receipt.
func TestAgentWritesWithoutTheWeightFlagSendNoWeight3894(t *testing.T) {
	for name, tc := range map[string]struct {
		op, field string
		argv      []string
	}{
		"create": {"CreateAgent", "createAgent", []string{"agent", "create", "--name", "Engineer"}},
		"update": {"UpdateAgent", "updateAgent", []string{"agent", "update", "agt1", "--name", "Renamed"}},
	} {
		t.Run(name, func(t *testing.T) {
			calls, out, err := runTeamTask(t, map[string]string{tc.op: `{"data":{"` + tc.field + `":` + agentJSON + `}}`}, tc.argv...)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(findCall(t, calls, tc.op).RawVars), "waitingTaskWeight") || strings.Contains(out, "waiting task weight") {
				t.Fatalf("no weight flag: nothing about the weight:\n%s", out)
			}
		})
	}
}

// Delta 2. NaN and the infinities have no JSON form: a usage error before any request.
func TestAgentWaitingTaskWeightNotANumberIsAUsageError3894(t *testing.T) {
	for name, w := range weightWrites3894() {
		for _, typed := range []string{"NaN", "Inf", "+Inf", "-Inf"} {
			t.Run(name+" "+typed, func(t *testing.T) {
				argv := append(append([]string{}, w.argv...), "--waiting-task-weight="+typed)
				calls, _, err := runTeamTask(t, map[string]string{}, argv...)
				if err == nil || exitCodeFor(err) != exitcode.Usage {
					t.Fatalf("want a usage error, got %v", err)
				}
				for _, c := range *calls {
					if strings.HasPrefix(c.Op, "CreateAgent") || strings.HasPrefix(c.Op, "UpdateAgent") {
						t.Fatalf("nothing may be sent for %s: %s", typed, c.Op)
					}
				}
			})
		}
	}
}

// Delta 3. Kills: the weight and the limit in two mutations. One document carries both (and the
// may-edit setting and the other fields), so a refused weight leaves the limit unchanged: there
// is exactly one write request and it names both.
func TestAgentWeightAndLimitGoInOneMutation3894(t *testing.T) {
	const refused = `{"errors":[{"message":"waitingTaskWeight must be from 0.1 to 1","extensions":{"code":"BAD_USER_INPUT"}}]}`
	for name, w := range weightWrites3894() {
		t.Run(name, func(t *testing.T) {
			argv := append(append([]string{}, w.argv...), "--open-task-limit", "3", "--waiting-task-weight", "0.05", "--lifecycle", "LONG_LIVED")
			calls, _, err := runTeamTask(t, map[string]string{w.op: refused}, argv...)
			if err == nil {
				t.Fatal("want the refusal")
			}
			writes := 0
			for _, c := range *calls {
				if strings.HasPrefix(c.Op, "CreateAgent") || strings.HasPrefix(c.Op, "UpdateAgent") || strings.HasPrefix(c.Op, "SetAgent") {
					writes++
				}
			}
			if writes != 1 {
				t.Fatalf("one mutation carries the limit and the weight, got %d write requests: %+v", writes, *calls)
			}
			c := findCall(t, calls, w.op)
			if c.Vars["openTaskLimit"] != float64(3) || c.Vars["waitingTaskWeight"] != 0.05 || c.Vars["lifecycle"] != "LONG_LIVED" {
				t.Fatalf("limit, weight and lifecycle together: %s", c.RawVars)
			}
		})
	}
}

// Delta 3. Kills: a limit-only write moved onto the weight document. It keeps the limit document,
// which a server without the weight still accepts.
func TestAgentLimitOnlyWriteKeepsTheLimitDocument3894(t *testing.T) {
	for _, tc := range []struct {
		op, field string
		argv      []string
	}{
		{"CreateAgentWithOpenTaskLimit", "createAgent", []string{"agent", "create", "--name", "Engineer", "--open-task-limit", "3"}},
		{"UpdateAgentWithOpenTaskLimit", "updateAgent", []string{"agent", "update", "agt1", "--open-task-limit", "3"}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			calls, _, err := runTeamTask(t, map[string]string{tc.op: `{"data":{"` + tc.field + `":` + agentWithLimit3564("3") + `}}`}, tc.argv...)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(findCall(t, calls, tc.op).Query, "waitingTaskWeight") {
				t.Fatal("the limit document must not mention the weight")
			}
		})
	}
}

// Delta 3. An older server refuses the weight document by validation; the user gets a clear
// refusal naming the floor date and saying nothing was changed (exit 2).
func TestAgentWeightWriteOnAnOlderServerIsAClearRefusal3894(t *testing.T) {
	old := `{"errors":[{"message":"Unknown argument \"waitingTaskWeight\" on field \"Mutation.%s\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},` +
		`{"message":"Cannot query field \"waitingTaskWeight\" on type \"Agent\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	for name, w := range weightWrites3894() {
		t.Run(name, func(t *testing.T) {
			argv := append(append([]string{}, w.argv...), "--waiting-task-weight", "0.5")
			_, _, err := runTeamTask(t, map[string]string{w.op: strings.Replace(old, "%s", w.field, 1)}, argv...)
			if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("want a usage refusal, got %v", err)
			}
			for _, want := range []string{api.WaitingTaskWeightServerFloor, "nothing was changed"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("the refusal must say %q: %v", want, err)
				}
			}
		})
	}
	// A real business refusal is never read as an old server.
	_, _, err := runTeamTask(t, map[string]string{"UpdateAgentWithWaitingTaskWeight": `{"errors":[{"message":"no.","extensions":{"code":"FORBIDDEN"}}]}`},
		"agent", "update", "agt1", "--waiting-task-weight", "0.5")
	if err == nil || strings.Contains(err.Error(), api.WaitingTaskWeightServerFloor) {
		t.Fatalf("a FORBIDDEN is not an old server: %v", err)
	}
}

// Kills: field missing from get (text and --json); an older server keeps get working and shows
// the weight as unknown, as for the limit.
func TestAgentGetShowsTheWaitingTaskWeight3894(t *testing.T) {
	for name, tc := range map[string]struct{ resp, text, json string }{
		"set": {`{"data":{"agent":{"id":"agt1","waitingTaskWeight":0.4}}}`, "  waiting task weight: 0.4\n", `"waitingTaskWeight": 0.4`},
		"old server": {`{"errors":[{"message":"Cannot query field \"waitingTaskWeight\" on type \"Agent\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
			"  waiting task weight: unknown (server before " + api.WaitingTaskWeightServerFloor + ")\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := map[string]string{"GetAgent": `{"data":{"agent":` + agentJSON + `}}`, "GetAgentLifecycle": `{"data":{"agent":{"id":"agt1","lifecycle":"LONG_LIVED"}}}`,
				"GetAgentContextCap": `{"data":{"agent":{"id":"agt1","contextCap":null}}}`, "GetAgentWaitingTaskWeight": tc.resp}
			_, out, err := runTeamTask(t, r, "agent", "get", "agt1")
			if err != nil || !strings.Contains(out, tc.text) {
				t.Fatalf("%v\n%s", err, out)
			}
			_, out, err = runTeamTask(t, r, "agent", "get", "agt1", "--json")
			if err != nil {
				t.Fatal(err)
			}
			if tc.json == "" {
				if strings.Contains(out, "waitingTaskWeight") {
					t.Fatalf("an older server's get carries no waitingTaskWeight key:\n%s", out)
				}
			} else if !strings.Contains(out, tc.json) {
				t.Fatalf("--json:\n%s", out)
			}
		})
	}
}

func TestAgentGetWaitingTaskWeightOtherRefusalsSurface3894(t *testing.T) {
	r := map[string]string{"GetAgent": `{"data":{"agent":` + agentJSON + `}}`, "GetAgentLifecycle": `{"data":{"agent":{"id":"agt1","lifecycle":"LONG_LIVED"}}}`,
		"GetAgentContextCap":        `{"data":{"agent":{"id":"agt1","contextCap":null}}}`,
		"GetAgentWaitingTaskWeight": `{"errors":[{"message":"no.","extensions":{"code":"FORBIDDEN"}}]}`}
	if _, _, err := runTeamTask(t, r, "agent", "get", "agt1"); err == nil {
		t.Fatal("a refusal other than the unknown field must surface")
	}
}

// Split selection: no document an older server must keep answering selects the weight.
func TestNoSharedAgentDocumentSelectsTheWaitingTaskWeight3894(t *testing.T) {
	for name, q := range map[string]string{
		"GetAgent":                      gen.GetAgent_Operation,
		"CreateAgent":                   gen.CreateAgent_Operation,
		"UpdateAgent":                   gen.UpdateAgent_Operation,
		"CreateAgentWithLifecycle":      gen.CreateAgentWithLifecycle_Operation,
		"UpdateAgentWithLifecycle":      gen.UpdateAgentWithLifecycle_Operation,
		"CreateAgentWithContextCap":     gen.CreateAgentWithContextCap_Operation,
		"UpdateAgentWithContextCap":     gen.UpdateAgentWithContextCap_Operation,
		"CreateAgentSlug":               gen.CreateAgentSlug_Operation,
		"GetAgentLifecycle":             gen.GetAgentLifecycle_Operation,
		"GetAgentOpenTaskLimit":         gen.GetAgentOpenTaskLimit_Operation,
		"CreateAgentWithOpenTaskLimit":  gen.CreateAgentWithOpenTaskLimit_Operation,
		"UpdateAgentWithOpenTaskLimit":  gen.UpdateAgentWithOpenTaskLimit_Operation,
		"GetAgentMayEditAnyTask":        gen.GetAgentMayEditAnyTask_Operation,
		"CreateAgentWithMayEditAnyTask": gen.CreateAgentWithMayEditAnyTask_Operation,
		"UpdateAgentWithMayEditAnyTask": gen.UpdateAgentWithMayEditAnyTask_Operation,
	} {
		if strings.Contains(q, "waitingTaskWeight") {
			t.Errorf("%s mentions waitingTaskWeight; a server older than #6500 would reject it", name)
		}
	}
}

// Delta 3. The flag's help names the minimum server date, on create and update.
func TestAgentWaitingTaskWeightHelpNamesTheServerDate3894(t *testing.T) {
	for _, argv := range [][]string{{"agent", "create", "--help"}, {"agent", "update", "--help"}} {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs(argv)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		help := out.String()
		for _, want := range []string{"--waiting-task-weight", "server " + api.WaitingTaskWeightServerFloor + " or later", "same write"} {
			if !strings.Contains(help, want) {
				t.Errorf("%v help lacks %q:\n%s", argv, want, help)
			}
		}
	}
}

// A refused weight with every other flag the document carries: ONE write request, and no
// separate default-chat-home or index write ahead of it.
func TestAgentRefusedWeightWithEveryCarriedFlagWritesNothingElse3894(t *testing.T) {
	const refused = `{"errors":[{"message":"no.","extensions":{"code":"BAD_USER_INPUT"}}]}`
	for name, w := range map[string][]string{
		"update": {"agent", "update", "agt1", "--waiting-task-weight", "2", "--open-task-limit", "3", "--may-edit-any-task",
			"--default-chat-home", "PERSONAL", "--context-cap", "9000", "--surface", "chat", "--register-mention-only"},
		"update, home cleared": {"agent", "update", "agt1", "--waiting-task-weight", "2", "--clear-default-chat-home"},
		"create": {"agent", "create", "--name", "Engineer", "--slug", "eng", "--waiting-task-weight", "2", "--open-task-limit", "3",
			"--may-edit-any-task", "--context-cap", "9000", "--surface", "chat"},
	} {
		t.Run(name, func(t *testing.T) {
			op := "UpdateAgentWithWaitingTaskWeight"
			if w[1] == "create" {
				op = "CreateAgentWithWaitingTaskWeight"
			}
			calls, _, err := runTeamTask(t, map[string]string{op: refused}, w...)
			if err == nil {
				t.Fatal("want the refusal")
			}
			for _, c := range *calls {
				if c.Op != op && c.Op != "GetBoundSessionEnd" {
					t.Fatalf("only the one weight write may go out, got %s in %+v", c.Op, *calls)
				}
			}
			c := findCall(t, calls, op)
			if c.Vars["waitingTaskWeight"] != float64(2) || (name != "update, home cleared" && c.Vars["openTaskLimit"] != float64(3)) {
				t.Fatalf("carried flags must be in the one document: %s", c.RawVars)
			}
		})
	}
}

// F3: an accepted weight write counts as written, so a later failing request prints the
// partial-write note; a refused one stays silent.
func TestAgentWeightWriteCountsAsWrittenForTheNote3894(t *testing.T) {
	const note = "earlier changes in this command were already written"
	args := []string{"agent", "update", "agt1", "--waiting-task-weight", "0.5", "--tasks-index", "hrn:node:acme.com:sys:tasks"}
	ok := `{"data":{"updateAgent":` + agentWithWeight3894("0.5") + `}}`
	_, stderr, code, _ := mg3624Run(t, "", map[string]string{"UpdateAgentWithWaitingTaskWeight": ok, "SetAgentIndexRefs": mg3624Err("FORBIDDEN")}, args...)
	if code == 0 || !strings.Contains(stderr, note) {
		t.Fatalf("exit %d; the weight was written before the index failure: %s", code, stderr)
	}
	_, stderr, code, _ = mg3624Run(t, "", map[string]string{"UpdateAgentWithWaitingTaskWeight": mg3624Err("BAD_USER_INPUT")}, args...)
	if code == 0 || strings.Contains(stderr, note) {
		t.Fatalf("exit %d; nothing was written: %s", code, stderr)
	}
}

// F9: each weight document sends every argument and variable its base document does, so a flag
// combination cannot silently lose a field when the weight is added.
func TestWeightDocumentsCarryEveryVariableOfTheMayEditDocuments3894(t *testing.T) {
	vars := func(q string) map[string]bool {
		out := map[string]bool{}
		for _, m := range regexp.MustCompile(`\$(\w+):`).FindAllStringSubmatch(q, -1) {
			out[m[1]] = true
		}
		return out
	}
	for base, weight := range map[string][2]string{
		"create": {gen.CreateAgentWithMayEditAnyTask_Operation, gen.CreateAgentWithWaitingTaskWeight_Operation},
		"update": {gen.UpdateAgentWithMayEditAnyTask_Operation, gen.UpdateAgentWithWaitingTaskWeight_Operation},
	} {
		have := vars(weight[1])
		for v := range vars(weight[0]) {
			if !have[v] {
				t.Errorf("%s: the weight document lacks $%s the may-edit document carries", base, v)
			}
		}
		if !have["waitingTaskWeight"] {
			t.Errorf("%s: the weight document lacks $waitingTaskWeight", base)
		}
	}
}
