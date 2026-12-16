package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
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

// A raw memory id is not a URN: it reaches the mutation unchanged.
func TestMemberWritesSendRawIDUnchanged3988(t *testing.T) {
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	gql, captured := captureGraphQL(t, map[string]string{
		"RemoveMemoryMember": `{"data":{"removeMemoryMember":{"memoryId":"` + id + `","userId":"usr1"}}}`,
	})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"memory", "member", "rm", id, "--user", "usr1", "--yes", "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	var vars map[string]any
	_ = json.Unmarshal(captured["RemoveMemoryMember"], &vars)
	if vars["memoryRef"] != id || vars["userRef"] != "usr1" {
		t.Errorf("a raw id must reach the server unchanged, got %v", vars)
	}
}

// The pre-lookup used to answer an unknown or forbidden memory. Now the
// mutation does, and the CLI must still show its refusal with the matching
// exit code, one per write.
func TestMemberWritesShowTheServersRefusal3988(t *testing.T) {
	for _, tc := range []struct {
		op   string
		args []string
	}{
		{"AddMemoryMember", []string{"member", "add", "acme.com::gone", "--user", "usr1", "--role", "reader"}},
		{"UpdateMemoryMemberRole", []string{"member", "set-role", "acme.com::gone", "--user", "usr1", "--role", "reader"}},
		{"RemoveMemoryMember", []string{"member", "rm", "acme.com::gone", "--user", "usr1", "--yes"}},
	} {
		for _, refusal := range []struct {
			code, message string
			want          int
		}{
			{"MEMORY_NOT_FOUND", "memory not found", exitcode.NotFound},
			{"FORBIDDEN", "not allowed to change this memory's members", exitcode.Forbidden},
		} {
			t.Run(tc.op+"/"+refusal.code, func(t *testing.T) {
				gql, captured := captureGraphQL(t, map[string]string{
					tc.op: `{"errors":[{"message":"` + refusal.message + `","extensions":{"code":"` + refusal.code + `"}}]}`,
				})
				f, _ := testFactory(t)
				root := NewRootCmd(f)
				root.SetArgs(append(append([]string{"memory"}, tc.args...), "--server", gql.URL))
				err := root.Execute()
				if err == nil || !strings.Contains(err.Error(), refusal.message) {
					t.Fatalf("the server's refusal must be shown, got %v", err)
				}
				if got := exitCodeFor(err); got != refusal.want {
					t.Errorf("exit code = %d, want %d", got, refusal.want)
				}
				if _, ok := captured["GetMemory"]; ok {
					t.Error("no Query.memory lookup may precede the write")
				}
			})
		}
	}
}
