package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#4407 (hadron-server#8214), PR B: agent create|update --weight-expression <json>,
// --weight-expression-file <path|-> and, on update only, --clear-weight-expression. The text goes to the server
// exactly as given and the server judges it. Omitted sends nothing, clear sends an explicit null, a blank text is a
// usage error before any request. One document carries every other field, so the flags combine.

const expr4407 = `{"if":[{"<":[{"var":"task.weight"},2]},1,{"var":"task.weight"}]}`

func agentWithExpr4407(expr string) string {
	return strings.Replace(agentJSON, `"usesTasks":true,`, `"usesTasks":true,"weightExpression":`+expr+`,`, 1)
}

func exprResp4407(expr string) map[string]string {
	return map[string]string{
		"CreateAgentWithWeightExpression": `{"data":{"createAgent":` + agentWithExpr4407(expr) + `}}`,
		"UpdateAgentWithWeightExpression": `{"data":{"updateAgent":` + agentWithExpr4407(expr) + `}}`,
	}
}

var exprWrites4407 = map[string]struct {
	op   string
	argv []string
}{
	"create": {"CreateAgentWithWeightExpression", []string{"agent", "create", "--name", "Engineer"}},
	"update": {"UpdateAgentWithWeightExpression", []string{"agent", "update", "agt1"}},
}

func exprJSON4407() string { b, _ := json.Marshal(expr4407); return string(b) }

// The text is on the wire exactly as typed (no trim, no reformat) and the receipt shows what the server returned.
func TestAgentWeightExpressionIsSentExactlyAsGiven4407(t *testing.T) {
	typed := "  " + expr4407 + "\n"
	for name, w := range exprWrites4407 {
		t.Run(name, func(t *testing.T) {
			argv := append(append([]string{}, w.argv...), "--weight-expression", typed)
			calls, out, err := runTeamTask(t, exprResp4407(exprJSON4407()), argv...)
			if err != nil {
				t.Fatal(err)
			}
			if got := findCall(t, calls, w.op).Vars["weightExpression"].(string); got != typed {
				t.Fatalf("sent %q, want exactly %q", got, typed)
			}
			if !strings.Contains(out, "  weight expression: "+expr4407+"\n") {
				t.Errorf("receipt must show the stored text:\n%s", out)
			}
			_, jout, err := runTeamTask(t, exprResp4407(exprJSON4407()), append(argv, "--json")...)
			if err != nil || !strings.Contains(jout, `"weightExpression": `) {
				t.Fatalf("--json: %v\n%s", err, jout)
			}
		})
	}
}

// --weight-expression-file reads a file; "-" reads stdin for either source. Kills a file/stdin source dropped.
func TestAgentWeightExpressionFileAndStdin4407(t *testing.T) {
	path := filepath.Join(t.TempDir(), "expr.json")
	if err := os.WriteFile(path, []byte(expr4407+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		extra []string
		stdin string
	}{
		"file":             {[]string{"--weight-expression-file", path}, ""},
		"file dash":        {[]string{"--weight-expression-file", "-"}, expr4407 + "\n"},
		"inline dash":      {[]string{"--weight-expression", "-"}, expr4407 + "\n"},
		"file equals form": {[]string{"--weight-expression-file=" + path}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			calls, err := runWithStdin4407(t, exprResp4407(exprJSON4407()), tc.stdin, append(append([]string{}, exprWrites4407["update"].argv...), tc.extra...)...)
			if err != nil {
				t.Fatal(err)
			}
			if got := findCall(t, calls, "UpdateAgentWithWeightExpression").Vars["weightExpression"]; got != expr4407+"\n" {
				t.Fatalf("sent %q", got)
			}
		})
	}
}

// --clear-weight-expression sends an explicit null (the key present), on update only.
func TestAgentClearWeightExpressionSendsAnExplicitNull4407(t *testing.T) {
	calls, out, err := runTeamTask(t, exprResp4407("null"), "agent", "update", "agt1", "--clear-weight-expression")
	if err != nil {
		t.Fatal(err)
	}
	var vars map[string]json.RawMessage
	if err := json.Unmarshal(findCall(t, calls, "UpdateAgentWithWeightExpression").RawVars, &vars); err != nil {
		t.Fatal(err)
	}
	if v, ok := vars["weightExpression"]; !ok || string(v) != "null" {
		t.Fatalf("weightExpression must be present and null: %v", vars)
	}
	if !strings.Contains(out, "  weight expression: -\n") {
		t.Errorf("a cleared expression prints a dash:\n%s", out)
	}
	// Create has no clear flag.
	if _, _, err := runTeamTask(t, exprResp4407("null"), "agent", "create", "--name", "E", "--clear-weight-expression"); err == nil || exitCodeFor(err) != exitcode.Usage {
		t.Errorf("create must refuse --clear-weight-expression as an unknown flag: %v", err)
	}
}

// Omitted sends nothing: the plain document goes out and no weightExpression key rides any write.
func TestAgentWriteWithoutTheExpressionFlagsDoesNotSendIt4407(t *testing.T) {
	calls, _, err := runTeamTask(t, map[string]string{"UpdateAgent": `{"data":{"updateAgent":` + agentJSON + `}}`}, "agent", "update", "agt1", "--description", "x")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range *calls {
		if strings.Contains(c.Query, "weightExpression") && strings.HasPrefix(c.Op, "Update") {
			t.Fatalf("%s carries weightExpression without the flag", c.Op)
		}
	}
}

// Blank, mixed sources and clear-with-a-source are usage errors before ANY request.
func TestAgentWeightExpressionUsageErrorsSendNothing4407(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.json")
	_ = os.WriteFile(empty, []byte(" \n\t"), 0o600)
	cases := map[string][]string{
		"blank inline":          {"--weight-expression", ""},
		"blank spaces":          {"--weight-expression", "   "},
		"blank file":            {"--weight-expression-file", empty},
		"blank stdin":           {"--weight-expression", "-"},
		"missing file":          {"--weight-expression-file", filepath.Join(t.TempDir(), "nope")},
		"file flag empty path":  {"--weight-expression-file", ""},
		"both sources":          {"--weight-expression", expr4407, "--weight-expression-file", empty},
		"clear with text":       {"--clear-weight-expression", "--weight-expression", expr4407},
		"clear with file":       {"--clear-weight-expression", "--weight-expression-file", empty},
		"clear with other flag": {"--clear-weight-expression", "--weight-expression", ""},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			calls, err := runWithStdin4407(t, exprResp4407("null"), "", append(append([]string{}, exprWrites4407["update"].argv...), extra...)...)
			if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("want a usage error, got %v", err)
			}
			for _, c := range *calls {
				if strings.HasPrefix(c.Op, "Update") {
					t.Errorf("%s went out", c.Op)
				}
			}
		})
	}
}

// The expression combines with the other fields in the SAME document (one call, nothing half changed).
func TestAgentWeightExpressionCombinesWithTheOtherAgentFlags4407(t *testing.T) {
	for name, w := range exprWrites4407 {
		t.Run(name, func(t *testing.T) {
			argv := append(append([]string{}, w.argv...), "--weight-expression", expr4407, "--waiting-task-weight", "0.5", "--open-task-limit", "3")
			calls, _, err := runTeamTask(t, exprResp4407(exprJSON4407()), argv...)
			if err != nil {
				t.Fatal(err)
			}
			c := findCall(t, calls, w.op)
			if c.Vars["waitingTaskWeight"] != 0.5 || c.Vars["openTaskLimit"] != float64(3) || c.Vars["weightExpression"] != expr4407 {
				t.Fatalf("one document must carry all three: %s", c.RawVars)
			}
			n := 0
			for _, k := range *calls {
				if strings.Contains(k.Op, "Agent") && strings.Contains(k.Query, "mutation") {
					n++
				}
			}
			if n != 1 {
				t.Errorf("%d mutations went out", n)
			}
		})
	}
}

// The server's refusal of the text passes through with its code (BAD_USER_INPUT, exit 2); an old server is told so.
func TestAgentWeightExpressionRefusals4407(t *testing.T) {
	for name, w := range exprWrites4407 {
		t.Run(name, func(t *testing.T) {
			argv := append(append([]string{}, w.argv...), "--weight-expression", `{"nonsense":`)
			_, _, err := runTeamTask(t, map[string]string{w.op: `{"errors":[{"message":"weightExpression is not valid JSONLogic","extensions":{"code":"BAD_USER_INPUT"}}]}`}, argv...)
			if err == nil || !strings.Contains(err.Error(), "weightExpression is not valid JSONLogic") || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("the server's text and exit 2 must reach the user: %v", err)
			}
			_, _, err = runTeamTask(t, map[string]string{w.op: `{"errors":[{"message":"Unknown argument \"weightExpression\" on field \"Mutation.` + map[string]string{"create": "createAgent", "update": "updateAgent"}[name] + `\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`}, argv...)
			if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "2026-12-23") || !strings.Contains(err.Error(), "nothing was changed") {
				t.Fatalf("an old server must be told so with the date: %v", err)
			}
			_, _, err = runTeamTask(t, map[string]string{w.op: `{"errors":[{"message":"no.","extensions":{"code":"FORBIDDEN"}}]}`}, argv...)
			if err == nil || strings.Contains(err.Error(), "2026-12-23") {
				t.Fatalf("a FORBIDDEN is not an old server: %v", err)
			}
		})
	}
}

func TestAgentWeightExpressionHelp4407(t *testing.T) {
	for _, sub := range []string{"create", "update"} {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"agent", sub, "--help"})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		help := flat(out.String())
		for _, banned := range []string{"0.1 to 100", "lower-only"} {
			if strings.Contains(help, banned) {
				t.Errorf("%s help states a server limit as law (%q)", sub, banned)
			}
		}
		for _, want := range []string{"--weight-expression", "--weight-expression-file", "the server parses and judges it", "Needs server 2026-12-23 or later"} {
			if !strings.Contains(help, want) {
				t.Errorf("%s help lacks %q", sub, want)
			}
		}
		if got := strings.Contains(help, "--clear-weight-expression"); got != (sub == "update") {
			t.Errorf("%s: --clear-weight-expression present = %v", sub, got)
		}
	}
}

// runWithStdin4407 is runTeamTask with the command's stdin set.
func runWithStdin4407(t *testing.T, responses map[string]string, stdin string, argv ...string) (*[]attnCall, error) {
	t.Helper()
	writeTeamBinding(t)
	srv, calls := attnServer(t, responses)
	setTeamBindingServer(t, srv.URL)
	f, _ := testFactory(t)
	f.IOStreams.In = strings.NewReader(stdin)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, argv...))
	return calls, root.Execute()
}

// The chat home rides in the expression's document (one call), not in a second write of its own.
func TestAgentUpdateWeightExpressionCarriesTheChatHomeInOneCall4407(t *testing.T) {
	calls, _, err := runTeamTask(t, exprResp4407(exprJSON4407()), "agent", "update", "agt1", "--weight-expression", expr4407, "--default-chat-home", "PERSONAL")
	if err != nil {
		t.Fatal(err)
	}
	if c := findCall(t, calls, "UpdateAgentWithWeightExpression"); c.Vars["defaultChatHome"] != "PERSONAL" {
		t.Fatalf("the home must ride in the same document: %s", c.RawVars)
	}
	n := 0
	for _, k := range *calls {
		if strings.Contains(k.Query, "mutation") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d mutations went out, want 1", n)
	}
}
