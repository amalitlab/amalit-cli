package cmd

import (
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// hadron-cli#4011: hadron-server#6780 refuses a new spec in a memory that is part of an App, and
// in a personal or private memory, with SPEC_NOT_ALLOWED_IN_MEMORY. Like its sibling
// SPEC_NOT_ALLOWED_IN_AGENT_MEMORY (cli#3961) it is caller input: the caller picks another memory
// or drops the spec, so it exits 2 and the server's message prints unchanged.

const specNotAllowedInMemoryMsg4011 = "this memory is part of an App and cannot hold a spec"

func specNotAllowedInMemoryRefusal4011() string {
	return `{"errors":[{"message":"` + specNotAllowedInMemoryMsg4011 + `","extensions":{"code":"SPEC_NOT_ALLOWED_IN_MEMORY"}}],"data":null}`
}

func TestSpecNotAllowedInMemoryIsUsage4011(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		ops  map[string]string
	}{
		{"node update", []string{"node", "update", nodeURN, "--role", "spec"}, map[string]string{
			"ResolveUrn": resolveNodeJSON, "GetNode": `{"data":{"node":` + nodeDetailJSON + `}}`, "UpdateNode": specNotAllowedInMemoryRefusal4011(), "UpdateSpecNode": specNotAllowedInMemoryRefusal4011()}},
		{"agent clone", []string{"agent", "clone", "source", "--to", "org"}, map[string]string{
			"CloneAgentWithGrantReport": specNotAllowedInMemoryRefusal4011()}},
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
			if !strings.Contains(stderr.String(), specNotAllowedInMemoryMsg4011) {
				t.Errorf("stderr must carry the server's message\n%s", stderr.String())
			}
		})
	}
}
