package cmd

import (
	"encoding/json"
	"testing"
)

// cli#3988: member add, set-role and rm hand the memory URN to the mutation
// as given (canonicalized), without a memory(ref:) pre-lookup. That lookup is
// null for an organization OWNER who is not a member of an owner-less group
// memory, which stopped the very caller hadron-server#6765 admits.
func TestMemberWritesSendURNWithoutLookup3988(t *testing.T) {
	const member = `{"memoryMember":{"role":"reader","user":` + memUserJSON + `}}`
	for _, tc := range []struct {
		op, field, payload string
		args               []string
	}{
		{"AddMemoryMember", "addMemoryMember", member, []string{"member", "add", "acme.com::team", "--user", "usr1", "--role", "reader"}},
		{"UpdateMemoryMemberRole", "updateMemoryMemberRole", member, []string{"member", "set-role", "acme.com::team", "--user", "usr1", "--role", "reader"}},
		{"RemoveMemoryMember", "removeMemoryMember", `{"memoryId":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","userId":"usr1"}`, []string{"member", "rm", "acme.com::team", "--user", "usr1", "--yes"}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			gql, captured := captureGraphQL(t, map[string]string{
				// The OWNER case: Query.memory answers null.
				"GetMemory": `{"data":{"memory":null}}`,
				tc.op:       `{"data":{"` + tc.field + `":` + tc.payload + `}}`,
			})
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append(append([]string{"memory"}, tc.args...), "--server", gql.URL))
			if err := root.Execute(); err != nil {
				t.Fatalf("execute: %v", err)
			}
			if _, ok := captured["GetMemory"]; ok {
				t.Error("a member write must not pre-resolve the memory through Query.memory")
			}
			var vars map[string]any
			if err := json.Unmarshal(captured[tc.op], &vars); err != nil {
				t.Fatalf("%s was not sent: %v", tc.op, err)
			}
			if vars["memoryRef"] != "hrn:mem:acme.com:team" {
				t.Errorf("the URN should reach the server canonicalized, got %v", vars["memoryRef"])
			}
		})
	}
}
