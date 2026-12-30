package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4685: `amalit replace text` honours the saved memory (`amalit memory set-active`) only where it already has a
// selection that needs a memory: a bare --node loc, and --prefix. A saved memory is never the selection itself: a
// default must not widen a write into a whole-memory rewrite (R1). The confirmation names the memory and where it
// came from.

const replaceStub4685 = `{"data":{"searchReplaceInNodes":{"nodesScanned":4,"nodesChanged":2,"totalReplacements":3,"dryRun":true,"results":[]}}}`

func replaceStubs4685() map[string]string {
	return map[string]string{"ResolveUrn": resolveNodeJSON, "SearchReplaceInNodes": replaceStub4685}
}

type replaceInput4685 struct {
	NodeRefs   []string `json:"nodeRefs"`
	MemoryRefs []string `json:"memoryRefs"`
	Prefix     *string  `json:"prefix"`
	DryRun     *bool    `json:"dryRun"`
}

func replaceInput(t *testing.T, captured map[string]json.RawMessage) replaceInput4685 {
	t.Helper()
	var v struct {
		Input replaceInput4685 `json:"input"`
	}
	if err := json.Unmarshal(captured["SearchReplaceInNodes"], &v); err != nil {
		t.Fatalf("SearchReplaceInNodes variables: %v (%s)", err, captured["SearchReplaceInNodes"])
	}
	return v.Input
}

// A saved memory plus no selector is the usage refusal it always was, and nothing is sent.
func TestReplaceWithOnlyASavedMemoryStaysTheUsageRefusal4685(t *testing.T) {
	for _, args := range [][]string{
		{"replace", "text", "a", "b", "--field", "content"},
		{"replace", "text", "a", "b", "--field", "content", "--dry-run"},
		{"replace", "text", "a", "b", "--field", "content", "--prefix", "findings"},
		{"replace", "text", "a", "b", "--field", "content", "--yes"},
	} {
		stderr, captured, err := runAny1236(t, active1236, args...)
		if exitCodeFor(err) != exitcode.Usage {
			t.Errorf("%v: want a usage refusal, got %v", args, err)
		}
		if len(captured) != 0 {
			t.Errorf("%v: nothing may be sent, got %v", args, captured)
		}
		if strings.Contains(stderr, "using active memory") {
			t.Errorf("%v: the default was not used, so no note: %q", args, stderr)
		}
	}
}

// A bare --node loc composes with the saved memory, which names the node and selects nothing else.
func TestReplaceBareNodeLocTakesTheSavedMemoryAsItsHomeNotItsSelection4685(t *testing.T) {
	_, stderr, captured, err := run1236(t, "", active1236, replaceStubs4685(), "replace", "text", "a", "b", "--field", "content", "--node", bareLoc1236, "--dry-run")
	if err != nil {
		t.Fatalf("replace --node <bare loc> with a saved memory: %v", err)
	}
	if got := resolvedURN1236(t, captured); !strings.Contains(got, "acme.com:notes") || !strings.Contains(got, bareLoc1236) {
		t.Errorf("the loc must resolve in the saved memory, got %q", got)
	}
	in := replaceInput(t, captured)
	if len(in.NodeRefs) != 1 || in.NodeRefs[0] != "n1" {
		t.Errorf("the node must be the resolved one, got %v", in.NodeRefs)
	}
	if len(in.MemoryRefs) != 0 {
		t.Errorf("the saved memory must not select every node in it, got memoryRefs %v", in.MemoryRefs)
	}
	if !strings.Contains(stderr, activeNote1236) {
		t.Errorf("the default must be announced on stderr, got %q", stderr)
	}
}

// A fully qualified node names its own memory: the default is neither used nor announced.
func TestReplaceQualifiedNodeIgnoresTheSavedMemory4685(t *testing.T) {
	_, stderr, captured, err := run1236(t, "", active1236, replaceStubs4685(), "replace", "text", "a", "b", "--field", "content", "--node", qualified1236, "--dry-run")
	if err != nil {
		t.Fatalf("replace --node <urn>: %v", err)
	}
	in := replaceInput(t, captured)
	if len(in.MemoryRefs) != 0 || len(in.NodeRefs) != 1 || in.NodeRefs[0] != qualified1236 {
		t.Errorf("a qualified node goes as typed with no memory, got %+v", in)
	}
	if strings.Contains(stderr, "using active memory") {
		t.Errorf("the default was not used, so no note: %q", stderr)
	}
}

// --prefix narrows a memory SELECTION, so it needs -m: a saved memory would make it select a branch by itself, beside the
// node, and rewrite nodes the caller never named (cli#4685 BLIND P1). With a saved memory it stays the refusal.
func TestReplacePrefixWithOnlyASavedMemoryStaysRefused4685(t *testing.T) {
	for _, node := range []string{qualified1236, bareLoc1236} {
		stderr, captured, err := runAny1236(t, active1236, "replace", "text", "a", "b", "--field", "content", "--node", node, "--prefix", "findings", "--dry-run")
		if exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "--prefix requires --memory") {
			t.Errorf("--node %s --prefix: want the --prefix refusal, got %v", node, err)
		}
		if len(captured) != 0 {
			t.Errorf("--node %s --prefix: nothing may be sent, got %v", node, captured)
		}
		if strings.Contains(stderr, "using active memory") {
			t.Errorf("the default was not used, so no note: %q", stderr)
		}
	}
}

// --prefix with no saved memory and no -m keeps its refusal.
func TestReplacePrefixWithNoMemoryAtAllStaysRefused4685(t *testing.T) {
	_, _, captured, err := run1236(t, "", "", replaceStubs4685(), "replace", "text", "a", "b", "--field", "content", "--node", qualified1236, "--prefix", "findings", "--dry-run")
	if exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "--prefix requires --memory") {
		t.Fatalf("want today's refusal, got %v", err)
	}
	if len(captured) != 0 {
		t.Errorf("nothing may be sent, got %v", captured)
	}
}

// -m wins over the saved memory and is the selection it always was; no note.
func TestReplaceFlagBeatsTheSavedMemory4685(t *testing.T) {
	_, stderr, captured, err := run1236(t, "", active1236, replaceStubs4685(), "replace", "text", "a", "b", "--field", "content", "-m", flagMem1236, "--dry-run")
	if err != nil {
		t.Fatalf("replace -m: %v", err)
	}
	in := replaceInput(t, captured)
	if len(in.MemoryRefs) != 1 || in.MemoryRefs[0] != flagMem1236 {
		t.Errorf("-m must win, got %v", in.MemoryRefs)
	}
	if strings.Contains(stderr, "using active memory") {
		t.Errorf("no note when -m was given: %q", stderr)
	}
}

func replacePrompt4685(stderr string) string {
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, "Replace ") || strings.HasPrefix(l, "Replacing ") {
			return l
		}
	}
	return ""
}

// The question names the memory it resolved and where it came from, next to the count.
func TestReplacePromptNamesTheSavedMemoryAndItsSource4685(t *testing.T) {
	_, stderr, _, err := run1236(t, "y\n", active1236, map[string]string{
		"ResolveUrn":           resolveNodeJSON,
		"SearchReplaceInNodes": replaceStub4685,
	}, "replace", "text", "a", "b", "--field", "content", "--node", bareLoc1236)
	if err != nil {
		t.Fatalf("replace with a saved memory: %v", err)
	}
	p := replacePrompt4685(stderr)
	for _, want := range []string{"3 occurrence(s)", "2 node(s)", active1236, "saved default"} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt must contain %q, got %q", want, p)
		}
	}
}

func TestReplacePromptNamesTheFlagMemoryAndItsSource4685(t *testing.T) {
	_, stderr, _, err := run1236(t, "y\n", active1236, replaceStubs4685(), "replace", "text", "a", "b", "--field", "content", "-m", flagMem1236)
	if err != nil {
		t.Fatalf("replace -m: %v", err)
	}
	p := replacePrompt4685(stderr)
	if !strings.Contains(p, flagMem1236) || !strings.Contains(p, "--memory") || strings.Contains(p, active1236) {
		t.Errorf("the prompt must name the -m memory and say so, got %q", p)
	}
}

// With --yes there is no question, so the line printed before the write carries the same facts.
func TestReplaceYesLineNamesTheSavedMemory4685(t *testing.T) {
	_, stderr, _, err := run1236(t, "", active1236, replaceStubs4685(), "replace", "text", "a", "b", "--field", "content", "--node", bareLoc1236, "--yes")
	if err != nil {
		t.Fatalf("replace --yes: %v", err)
	}
	p := replacePrompt4685(stderr)
	if !strings.Contains(p, active1236) || !strings.Contains(p, "saved default") {
		t.Errorf("the --yes line must name the memory and its source, got %q", p)
	}
}

// A qualified node with no memory in play names none: there is nothing to say.
func TestReplacePromptNamesNoMemoryWhenNoneIsInPlay4685(t *testing.T) {
	_, stderr, _, err := run1236(t, "y\n", active1236, replaceStubs4685(), "replace", "text", "a", "b", "--field", "content", "--node", qualified1236)
	if err != nil {
		t.Fatalf("replace --node <urn>: %v", err)
	}
	if p := replacePrompt4685(stderr); strings.Contains(p, " in memory") || strings.Contains(p, "saved default") {
		t.Errorf("no memory is in play, got %q", p)
	}
}

// --json stdout is byte-identical with and without the saved memory: the note is stderr.
func TestReplaceJSONIsTheSameWithTheSavedMemory4685(t *testing.T) {
	with, _, _, err := run1236(t, "", active1236, replaceStubs4685(), "replace", "text", "a", "b", "--field", "content", "--node", bareLoc1236, "--dry-run", "--json")
	if err != nil {
		t.Fatal(err)
	}
	without, _, _, err := run1236(t, "", "", replaceStubs4685(), "replace", "text", "a", "b", "--field", "content", "--node", "hrn:node:acme.com:notes:"+bareLoc1236, "--dry-run", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if with != without {
		t.Errorf("stdout differs:\n%s\n%s", with, without)
	}
}
