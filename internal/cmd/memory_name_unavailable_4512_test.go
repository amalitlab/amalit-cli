package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4512: since amalit-server#8637 four memory mutations refuse a name with MEMORY_NAME_UNAVAILABLE, where they
// answered CONFLICT before. A script that tests for the Conflict exit (5) must keep seeing it, and the server's one
// message is shown as given: no slug appended, never the word "taken" (cor:api:260:01).
func TestMemoryNameUnavailableExitsConflict4512(t *testing.T) {
	const message = "That name can't be used for a memory here. Choose another one."
	refusal := func(op string) map[string]string {
		return map[string]string{op: `{"errors":[{"message":"` + message + `","extensions":{"code":"MEMORY_NAME_UNAVAILABLE"}}]}`}
	}
	cases := []struct {
		name string
		op   string
		args []string
		more map[string]string
		slug string
	}{
		{"createMemory with a slug", "CreateMemoryWithSlug", []string{"memory", "set", "--org", "acme.com", "--name", "Jens", "--slug", "jens-notes"}, nil, "jens-notes"},
		{"cloneMemory", "CloneMemory", []string{"memory", "clone", "acme.com::kb", "--target-urn", "acme.com::kb-fork"}, nil, "kb-fork"},
		{"extractParentNodeToMemory", "ExtractParentNodeToMemory", []string{"memory", "extract", nodeURN, "acme.com::auth-kb"}, map[string]string{"ResolveUrn": resolveNodeJSON}, "auth-kb"},
		{"updateMemory rename", "UpdateMemory", []string{"memory", "set", "acme.com::kb", "--slug", "renamed-kb"}, map[string]string{"GetMemory": `{"data":{"memory":` + memoryJSON + `}}`}, "renamed-kb"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			responses := refusal(c.op)
			for k, v := range c.more {
				responses[k] = v
			}
			gql, _ := captureGraphQL(t, responses)
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append(c.args, "--server", gql.URL))
			err := root.Execute()
			if err == nil {
				t.Fatal("the refusal must fail the command")
			}
			if got := exitCodeFor(err); got != exitcode.Conflict {
				t.Errorf("exit code = %d, want %d (Conflict); err: %v", got, exitcode.Conflict, err)
			}
			if !strings.Contains(err.Error(), message) {
				t.Errorf("the server's message must be shown as given, got %q", err.Error())
			}
			if strings.Contains(strings.ToLower(err.Error()), "taken") {
				t.Errorf("must never say the name is taken: %q", err.Error())
			}
			if strings.Contains(err.Error(), c.slug) {
				t.Errorf("must not append the slug %q: %q", c.slug, err.Error())
			}
		})
	}
}
