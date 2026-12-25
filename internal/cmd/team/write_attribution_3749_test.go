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
	// 4 = createUserApiKey, addOrgMember, updateOrgMember, createUserInvitation. deleteUser was a fifth at cli#4212; from server
	// 9e3e55af3 (hadron-internal#29) its description says a caller who is not a person on a fresh sign-in is refused
	// FRESH_SIGN_IN_REQUIRED first, so the derivation no longer finds it. It stays in appLessWriteField and authoredWriteField.
	if doors < 4 {
		t.Fatalf("found %d passkey-confirmed doors, want at least 4: the derivation reads nothing", doors)
	}
}
