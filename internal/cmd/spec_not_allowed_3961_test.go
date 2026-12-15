package cmd

import (
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// hadron-cli#3961: hadron-server#6638 refuses a spec node in an Agent's own system memory
// with SPEC_NOT_ALLOWED_IN_AGENT_MEMORY from every door. It is caller input (the caller
// picks another memory or drops the spec), so one mapping exits 2, like JSON_KEY_RESERVED;
// the unlisted default is 1. The server's message prints unchanged.

const specNotAllowedMsg3961 = "this memory is an Agent's own system memory and cannot hold a spec"

func specNotAllowedRefusal3961() string {
	return `{"errors":[{"message":"` + specNotAllowedMsg3961 + `","extensions":{"code":"SPEC_NOT_ALLOWED_IN_AGENT_MEMORY"}}],"data":null}`
}

func TestSpecNotAllowedInAgentMemoryIsUsage3961(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		ops  map[string]string
	}{
		{"node update", []string{"node", "update", nodeURN, "--role", "spec"}, map[string]string{
			"ResolveUrn": resolveNodeJSON, "GetNode": `{"data":{"node":` + nodeDetailJSON + `}}`, "UpdateNode": specNotAllowedRefusal3961(), "UpdateSpecNode": specNotAllowedRefusal3961()}},
		{"agent clone", []string{"agent", "clone", "source", "--to", "org"}, map[string]string{
			"CloneAgentWithGrantReport": specNotAllowedRefusal3961()}},
		{"agent clone legacy", []string{"agent", "clone", "source", "--to", "org"}, map[string]string{
			"CloneAgentWithGrantReport": `{"errors":[{"message":"Cannot query field \"cloneAgentWithGrantReport\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
			"CloneAgent":                specNotAllowedRefusal3961()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gql := fakeGraphQL(t, tc.ops)
			f, _ := testFactory(t)
			var stderr strings.Builder
			f.IOStreams.ErrOut = &stderr
			root := NewRootCmd(f)
			args := append(tc.args, "--server", gql.URL)
			root.SetArgs(args)
			err := root.Execute()
			if err == nil {
				t.Fatal("the refusal must fail the command")
			}
			if code := renderFailure(f, args, err); code != exitcode.Usage {
				t.Errorf("exit %d, want %d (usage)\n%s", code, exitcode.Usage, stderr.String())
			}
			if !strings.Contains(stderr.String(), specNotAllowedMsg3961) {
				t.Errorf("stderr must carry the server's message\n%s", stderr.String())
			}
		})
	}
}

func TestSystemMemoryFlagHelpNamesTheSpecRefusal3961(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"agent", "create", "--help"})
	_ = root.Execute()
	if !strings.Contains(out.String(), "refused if the memory already holds a spec") {
		t.Errorf("--system-memory help must say the memory is refused if it already holds a spec")
	}
}
