package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#1236: `amalit memory set-active` is honoured by the commands that take -m to name the one memory a
// bare loc or a write lands in. Precedence: -m, then the saved memory, then today's refusal. A fully
// qualified ref is never overridden, the note goes to stderr only, and a destructive command's prompt
// names the memory the request will land in.

const (
	active1236     = "hrn:mem:acme.com:notes"
	flagMem1236    = "hrn:mem:acme.com:kb"
	bareLoc1236    = "findings:flaky-ci"
	qualified1236  = "hrn:node:acme.com:other:findings:flaky-ci"
	activeNote1236 = "note: using active memory " + active1236 + " (amalit memory set-active)"
)

func nodeStubs1236() map[string]string {
	return map[string]string{
		"ResolveUrn": resolveNodeJSON,
		"GetNode":    `{"data":{"node":` + nodeDetailJSON + `}}`,
		"DeleteNode": `{"data":{"deleteNode":true}}`,
	}
}

// run1236 saves active (when non-empty) the way a user does, then runs args against the fake server.
func run1236(t *testing.T, answers, active string, stubs map[string]string, args ...string) (stdout, stderr string, captured map[string]json.RawMessage, err error) {
	t.Helper()
	gql, cap := captureGraphQL(t, stubs)
	f, out, errOut := testFactoryTTY(t, answers)
	if active != "" {
		cfg := NewRootCmd(f)
		cfg.SetArgs([]string{"config", "set", "memory", active})
		if e := cfg.Execute(); e != nil {
			t.Fatalf("config set memory: %v", e)
		}
		out.Reset() // `config set` confirms on the shared streams; the command under test starts clean
		errOut.Reset()
	}
	root := NewRootCmd(f)
	root.SetArgs(append(args, "--server", gql.URL))
	err = root.Execute()
	return out.String(), errOut.String(), cap, err
}

// runAny1236 is run1236 against a server that refuses every operation: the tests that use it read the
// requests (or the stderr note), not an answer.
func runAny1236(t *testing.T, active string, args ...string) (stderr string, captured map[string]json.RawMessage, err error) {
	t.Helper()
	gql, cap := captureGraphQLFunc(t, func(string) string { return `{"errors":[{"message":"stop here"}]}` })
	f, out, errOut := testFactoryTTY(t, "")
	if active != "" {
		cfg := NewRootCmd(f)
		cfg.SetArgs([]string{"config", "set", "memory", active})
		if e := cfg.Execute(); e != nil {
			t.Fatalf("config set memory: %v", e)
		}
		out.Reset()
		errOut.Reset()
	}
	root := NewRootCmd(f)
	root.SetArgs(append(args, "--server", gql.URL))
	err = root.Execute()
	return errOut.String(), cap, err
}

// promptLine1236 is the confirmation question itself, not the note printed before it.
func promptLine1236(stderr string) string {
	for _, l := range strings.Split(stderr, "\n") {
		if strings.Contains(l, "Delete ") {
			return l
		}
	}
	return ""
}

func resolvedURN1236(t *testing.T, captured map[string]json.RawMessage) string {
	t.Helper()
	var v struct {
		Urn string `json:"urn"`
	}
	if err := json.Unmarshal(captured["ResolveUrn"], &v); err != nil {
		t.Fatalf("ResolveUrn variables: %v (%s)", err, captured["ResolveUrn"])
	}
	return v.Urn
}

func TestNodeGetBareLocTakesTheActiveMemory1236(t *testing.T) {
	_, errOut, captured, err := run1236(t, "", active1236, nodeStubs1236(), "node", "get", bareLoc1236)
	if err != nil {
		t.Fatalf("node get with a saved memory: %v", err)
	}
	if got := resolvedURN1236(t, captured); !strings.Contains(got, "acme.com:notes") || !strings.Contains(got, bareLoc1236) {
		t.Errorf("the loc must resolve in the active memory, got %q", got)
	}
	if !strings.Contains(errOut, activeNote1236) {
		t.Errorf("the default must be announced on stderr, got %q", errOut)
	}
}

func TestNodeGetFlagBeatsTheActiveMemoryWithNoNote1236(t *testing.T) {
	_, errOut, captured, err := run1236(t, "", active1236, nodeStubs1236(), "node", "get", bareLoc1236, "-m", flagMem1236)
	if err != nil {
		t.Fatalf("node get -m: %v", err)
	}
	if got := resolvedURN1236(t, captured); !strings.Contains(got, "acme.com:kb") || strings.Contains(got, "acme.com:notes") {
		t.Errorf("-m must win over the saved memory, got %q", got)
	}
	if strings.Contains(errOut, "using active memory") {
		t.Errorf("no note when -m was given: %q", errOut)
	}
}

func TestNodeGetQualifiedURNIsNeverOverriddenByTheActiveMemory1236(t *testing.T) {
	_, errOut, captured, err := run1236(t, "", active1236, nodeStubs1236(), "node", "get", qualified1236)
	if err != nil {
		t.Fatalf("node get <urn>: %v", err)
	}
	if got := resolvedURN1236(t, captured); !strings.Contains(got, "acme.com:other") || strings.Contains(got, "acme.com:notes") {
		t.Errorf("a qualified URN reads its own memory, got %q", got)
	}
	if strings.Contains(errOut, "using active memory") {
		t.Errorf("the default was not used, so no note: %q", errOut)
	}
}

func TestNodeGetBareLocWithNoDefaultAndNoFlagRefusesAsBefore1236(t *testing.T) {
	_, _, captured, err := run1236(t, "", "", nodeStubs1236(), "node", "get", bareLoc1236)
	if exitCodeFor(err) != exitcode.Usage {
		t.Fatalf("a bare loc with nothing to resolve it must stay a usage refusal, got %v", err)
	}
	if _, called := captured["ResolveUrn"]; called {
		t.Error("nothing may be sent for a refused ref")
	}
}

// --json stdout is a stable contract: the default changes where the loc resolves, never the shape or bytes.
func TestNodeGetJSONStdoutIsByteIdenticalWithAndWithoutTheDefault1236(t *testing.T) {
	withDefault, errOut, _, err := run1236(t, "", active1236, nodeStubs1236(), "node", "get", bareLoc1236, "--json")
	if err != nil {
		t.Fatalf("with the default: %v", err)
	}
	withFlag, _, _, err := run1236(t, "", "", nodeStubs1236(), "node", "get", bareLoc1236, "-m", active1236, "--json")
	if err != nil {
		t.Fatalf("with -m: %v", err)
	}
	if withDefault != withFlag {
		t.Errorf("--json stdout differs:\n default: %s\n -m:      %s", withDefault, withFlag)
	}
	if strings.Contains(withDefault, "using active memory") {
		t.Errorf("the note must never reach stdout: %s", withDefault)
	}
	if !strings.Contains(errOut, activeNote1236) {
		t.Errorf("the note belongs on stderr: %q", errOut)
	}
}

func TestNodeRmPromptNamesTheMemoryTheDeleteLandsIn1236(t *testing.T) {
	_, errOut, captured, err := run1236(t, "n\n", active1236, nodeStubs1236(), "node", "rm", bareLoc1236)
	if exitCodeFor(err) != exitcode.Cancelled {
		t.Fatalf("declining must cancel, got %v", err)
	}
	// The note on the line above also names the memory; the question itself must too.
	if q := promptLine1236(errOut); !strings.Contains(q, active1236) {
		t.Errorf("the prompt must name the memory it will delete in, got %q", q)
	}
	if _, called := captured["DeleteNode"]; called {
		t.Error("the delete ran after a declined prompt")
	}
	if got := resolvedURN1236(t, captured); !strings.Contains(got, "acme.com:notes") {
		t.Errorf("the target must resolve in the memory the prompt names, got %q", got)
	}
}

func TestNodeRmFlagMemoryIsWhatThePromptNames1236(t *testing.T) {
	_, errOut, captured, err := run1236(t, "n\n", active1236, nodeStubs1236(), "node", "rm", bareLoc1236, "-m", flagMem1236)
	if exitCodeFor(err) != exitcode.Cancelled {
		t.Fatalf("declining must cancel, got %v", err)
	}
	if !strings.Contains(errOut, flagMem1236) || strings.Contains(errOut, active1236) {
		t.Errorf("the prompt must name -m's memory, not the saved one: %q", errOut)
	}
	if got := resolvedURN1236(t, captured); !strings.Contains(got, "acme.com:kb") {
		t.Errorf("the target must resolve in -m's memory, got %q", got)
	}
}

func TestNodeRmYesWithTheDefaultNotesItAndDeletesOnlyThere1236(t *testing.T) {
	_, errOut, captured, err := run1236(t, "", active1236, nodeStubs1236(), "node", "rm", bareLoc1236, "--yes")
	if err != nil {
		t.Fatalf("node rm --yes: %v", err)
	}
	if !strings.Contains(errOut, activeNote1236) {
		t.Errorf("--yes skips the prompt, so the note is the record: %q", errOut)
	}
	if _, called := captured["DeleteNode"]; !called {
		t.Fatal("the delete must run")
	}
	if got := resolvedURN1236(t, captured); !strings.Contains(got, "acme.com:notes") {
		t.Errorf("the delete must land in the active memory, got %q", got)
	}
}

func TestNodeRmWithNoDefaultAndNoFlagRefusesAsBefore1236(t *testing.T) {
	_, _, captured, err := run1236(t, "", "", nodeStubs1236(), "node", "rm", bareLoc1236, "--yes")
	if exitCodeFor(err) != exitcode.Usage {
		t.Fatalf("a bare loc with nothing to resolve it must stay a usage refusal, got %v", err)
	}
	if _, called := captured["DeleteNode"]; called {
		t.Error("nothing may be deleted on a refusal")
	}
}

// An optional -m that only narrows a list is NOT defaulted: a saved memory must never shrink a result
// without the caller asking. Each case sends the command with a saved memory and no -m, and asserts the
// request carries no memory.
func TestListCommandsIgnoreTheActiveMemory1236(t *testing.T) {
	for _, tc := range []struct {
		name string
		op   string
		args []string
	}{
		{"node list", "FindNodes", []string{"node", "list"}},
		{"search", "SearchNodes", []string{"search", "flaky"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, errOut, captured, _ := run1236(t, "", active1236, map[string]string{tc.op: `{"data":{"nodes":[]}}`}, tc.args...)
			if strings.Contains(errOut, "using active memory") {
				t.Errorf("no note: the default was not used: %q", errOut)
			}
			if strings.Contains(string(captured[tc.op]), "acme.com") {
				t.Errorf("a saved memory must not narrow %s, request carried it: %s", tc.name, captured[tc.op])
			}
		})
	}
}

func TestEdgeListTakesTheActiveMemoryOnlyToNameANode1236(t *testing.T) {
	errOut, captured, _ := runAny1236(t, active1236, "edge", "list", bareLoc1236)
	if !strings.Contains(errOut, activeNote1236) {
		t.Errorf("a node named by a bare loc takes the default: %q", errOut)
	}
	if got := resolvedURN1236(t, captured); !strings.Contains(got, "acme.com:notes") {
		t.Errorf("the node must resolve in the active memory, got %q", got)
	}
}

func TestRequiredMemoryCommandsTakeTheDefaultAndRefuseAsBeforeWithout1236(t *testing.T) {
	cases := []struct {
		name string
		op   string
		args []string
	}{
		{"object find", "FindObjects", []string{"object", "find", "--type", "competitor"}},
		{"object create", "CreateObject", []string{"object", "create", "--type", "competitor", "--fields", `{"a":1}`}},
		{"asset upload", "", []string{"asset", "upload", "/nonexistent-1236"}},
		{"node match-paths", "MatchNodePaths", []string{"node", "match-paths", "lib/a.dart"}},
	}
	for _, tc := range cases {
		t.Run(tc.name+" with the default", func(t *testing.T) {
			errOut, _, err := runAny1236(t, active1236, tc.args...)
			if err != nil && (strings.Contains(err.Error(), `required flag(s) "memory"`) || strings.Contains(err.Error(), "-m/--memory is required")) {
				t.Fatalf("a saved memory must satisfy the required -m, got %v", err)
			}
			if !strings.Contains(errOut, activeNote1236) {
				t.Errorf("the default must be announced: %q", errOut)
			}
		})
		t.Run(tc.name+" without it", func(t *testing.T) {
			_, _, err := runAny1236(t, "", tc.args...)
			if exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("with no -m and no saved memory the refusal is unchanged (usage), got %v", err)
			}
		})
	}
}

func TestNodeCreateNamesTheTargetFromTheDefaultOrRefusesAsBefore1236(t *testing.T) {
	args := []string{"node", "create", "--loc", "findings:x", "--name", "X", "--content", "c"}
	errOut, _, err := runAny1236(t, active1236, args...)
	if err != nil && strings.Contains(err.Error(), "pass --memory or --install") {
		t.Fatalf("a saved memory must name the target, got %v", err)
	}
	if !strings.Contains(errOut, activeNote1236) {
		t.Errorf("the default must be announced: %q", errOut)
	}
	_, _, err = runAny1236(t, "", args...)
	if exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "--memory or --install") {
		t.Fatalf("with nothing saved the refusal is unchanged, got %v", err)
	}
}

// --install names the memory itself, so the saved memory neither competes with it nor is announced.
func TestInstallTargetIsNeverCombinedWithTheActiveMemory1236(t *testing.T) {
	for _, args := range [][]string{
		{"node", "get", bareLoc1236, "--install", "acme/agent"},
		{"node", "create", "--loc", "findings:x", "--name", "X", "--install", "acme/agent"},
	} {
		errOut, _, _ := runAny1236(t, active1236, args...)
		if strings.Contains(errOut, "using active memory") {
			t.Errorf("%v: --install already names the memory, no note: %q", args[:2], errOut)
		}
	}
}

// Every delete prompt that takes the default names the memory it lands in (LOCAL P2 on #4684).
func TestOtherDeletePromptsNameTheMemory1236(t *testing.T) {
	for _, args := range [][]string{
		{"node", "revision", "clear", bareLoc1236},
		{"node", "merge", bareLoc1236, "--into", "findings:other", "--delete-source"},
	} {
		gql, _ := captureGraphQLFunc(t, func(op string) string {
			if op == "ResolveUrn" {
				return resolveNodeJSON
			}
			return `{"errors":[{"message":"stop here"}]}`
		})
		f, out, errOut := testFactoryTTY(t, "n\n")
		cfg := NewRootCmd(f)
		cfg.SetArgs([]string{"config", "set", "memory", active1236})
		if err := cfg.Execute(); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		errOut.Reset()
		root := NewRootCmd(f)
		root.SetArgs(append(append([]string{}, args...), "--server", gql.URL))
		_ = root.Execute()
		var q string
		for _, l := range strings.Split(errOut.String(), "\n") {
			if !strings.HasPrefix(l, "note:") && strings.Contains(l, "(y/N)") {
				q = l
			}
		}
		if !strings.Contains(q, active1236) {
			t.Errorf("%v: the prompt must name the memory, got %q (stderr %q)", args[:3], q, errOut.String())
		}
	}
}

// Every call site that takes the default is pinned here (BLIND P2 on #4684: removing the call from
// comment, edge create, node update, move, export or revision kept the suite green). A saved memory plus a
// bare loc must announce the note; the same command given a qualified URN must not (BLIND F3).
func TestEveryWiredCommandTakesTheDefaultForABareLocAndNotForAQualifiedRef1236(t *testing.T) {
	const other = "hrn:node:acme.com:other:findings:y"
	cases := []struct {
		name         string
		bare, qualed []string
	}{
		{"node update", []string{"node", "update", bareLoc1236, "--name", "N"}, []string{"node", "update", qualified1236, "--name", "N"}},
		{"node move", []string{"node", "move", bareLoc1236, "--to-urn", other}, []string{"node", "move", qualified1236, "--to-urn", other}},
		{"node clone", []string{"node", "clone", bareLoc1236, "--to-urn", other}, []string{"node", "clone", qualified1236, "--to-urn", other}},
		{"node export", []string{"node", "export", bareLoc1236}, []string{"node", "export", qualified1236}},
		{"node restore", []string{"node", "restore", bareLoc1236}, []string{"node", "restore", qualified1236}},
		{"node set-properties", []string{"node", "set-properties", bareLoc1236, "--patch", `{"a":1}`}, []string{"node", "set-properties", qualified1236, "--patch", `{"a":1}`}},
		{"node merge", []string{"node", "merge", bareLoc1236, "--into", "findings:z", "--yes"}, []string{"node", "merge", qualified1236, "--into", other, "--yes"}},
		{"node revision list", []string{"node", "revision", "list", bareLoc1236}, []string{"node", "revision", "list", qualified1236}},
		{"node revision clear", []string{"node", "revision", "clear", bareLoc1236, "--yes"}, []string{"node", "revision", "clear", qualified1236, "--yes"}},
		{"node provenance", []string{"node", "provenance", bareLoc1236, "--revision", "1"}, []string{"node", "provenance", qualified1236, "--revision", "1"}},
		{"node check-schema", []string{"node", "check-schema", bareLoc1236}, []string{"node", "check-schema", qualified1236}},
		{"node open", []string{"node", "open", bareLoc1236, "--print"}, []string{"node", "open", qualified1236, "--print"}},
		{"node next", []string{"node", "next", bareLoc1236}, []string{"node", "next", qualified1236}},
		{"edge create", []string{"edge", "create", "--from", bareLoc1236, "--to", "findings:z", "--name", "routes-to"}, []string{"edge", "create", "--from", qualified1236, "--to", other, "--name", "routes-to"}},
		{"comment read", []string{"comment", "list", bareLoc1236}, []string{"comment", "list", qualified1236}},
		{"comment create", []string{"comment", "create", bareLoc1236, "--body", "hi"}, []string{"comment", "create", qualified1236, "--body", "hi"}},
		{"comment edit", []string{"comment", "edit", bareLoc1236, "--body", "hi", "--expected-revision", "1"}, []string{"comment", "edit", qualified1236, "--body", "hi", "--expected-revision", "1"}},
		{"comment add", []string{"comment", "add", bareLoc1236, "--body", "hi"}, []string{"comment", "add", qualified1236, "--body", "hi"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errOut, _, _ := runAny1236(t, active1236, tc.bare...)
			if strings.Contains(errOut, "unknown command") || strings.Contains(errOut, "accepts") {
				t.Fatalf("test arguments are wrong for %s: %q", tc.name, errOut)
			}
			if !strings.Contains(errOut, activeNote1236) {
				t.Errorf("a bare loc must take the saved memory (note on stderr), got %q", errOut)
			}
			errOut, _, _ = runAny1236(t, active1236, tc.qualed...)
			if strings.Contains(errOut, "using active memory") {
				t.Errorf("a qualified ref names its own memory: no default, no note, got %q", errOut)
			}
		})
	}
}
