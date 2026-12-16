package team

import (
	"os"
	"testing"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

// cli#3749 (QA F1 on #4087): the server warns or refuses a write that names no
// task only when it sees the worker, so every mutation that takes authoredWith
// must carry the bound worktree's session. Derived from the schema snapshot, so
// a door the server adds fails here until it is listed.
func TestEveryClaimTakingMutationCarriesTheSession3749(t *testing.T) {
	raw, err := os.ReadFile("../../../schema/schema.graphql")
	if err != nil {
		t.Fatal(err)
	}
	schema, gerr := gqlparser.LoadSchema(&ast.Source{Name: "schema.graphql", Input: string(raw)})
	if gerr != nil {
		t.Fatal(gerr)
	}
	doors := 0
	for _, field := range schema.Mutation.Fields {
		takes := false
		for _, arg := range field.Arguments {
			takes = takes || arg.Name == "authoredWith"
			if in := schema.Types[arg.Type.Name()]; in != nil && in.Kind == ast.InputObject && in.Fields.ForName("authoredWith") != nil {
				takes = true
			}
		}
		if !takes {
			continue
		}
		doors++
		if !authoredWriteField(field.Name) {
			t.Errorf("%s takes authoredWith but is not in authoredWriteField", field.Name)
		}
	}
	if doors < 10 {
		t.Fatalf("found %d claim-taking mutations: the derivation reads nothing", doors)
	}
}
