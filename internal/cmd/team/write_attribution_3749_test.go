package team

import (
	"os"
	"strings"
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

// cli#4212: a mutation the server judges differently for a worker session (the passkey-confirmed doors answer
// PASSKEY_CONFIRMATION_UNAVAILABLE / WORKER_SESSION) must carry the session, or the server sees the holder and stages
// a request for them. Derived from the snapshot's own descriptions, so a door that gains the sentence fails until listed.
func TestEveryPasskeyConfirmedDoorCarriesTheSession4212(t *testing.T) {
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
		if !strings.Contains(field.Description, "PASSKEY_CONFIRMATION_UNAVAILABLE") {
			continue
		}
		doors++
		if !appLessWriteField(field.Name) {
			t.Errorf("%s answers PASSKEY_CONFIRMATION_UNAVAILABLE but is not an App-less door (appLessWriteField)", field.Name)
		}
		if !authoredWriteField(field.Name) {
			t.Errorf("%s answers PASSKEY_CONFIRMATION_UNAVAILABLE to a worker session but is not in authoredWriteField", field.Name)
		}
	}
	// 4 = createUserApiKey, addOrgMember, updateOrgMember, createUserInvitation. deleteUser was the fifth at cli#4212;
	// from amalit-server 97dc567693 its description says FRESH_SIGN_IN_REQUIRED refuses a worker session before the
	// passkey confirmation, so it no longer answers PASSKEY_CONFIRMATION_UNAVAILABLE (it stays listed as App-less/authored).
	if doors < 4 {
		t.Fatalf("found %d passkey-confirmed doors, want at least 4: the derivation reads nothing", doors)
	}
}
