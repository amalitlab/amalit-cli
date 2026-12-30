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
	}
	root := NewRootCmd(f)
	root.SetArgs(append(args, "--server", gql.URL))
	err = root.Execute()
	return out.String(), errOut.String(), cap, err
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
	if !strings.Contains(errOut, active1236) {
		t.Errorf("the prompt must name the memory it will delete in, got %q", errOut)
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
