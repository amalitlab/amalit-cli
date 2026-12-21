package api

import (
	"errors"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

func TestIsRequiredArgumentMissing4138(t *testing.T) {
	const msg = `Field "updateMemoryShareRole" argument "role" of type "MemoryShareRole!" is required, but it was not provided.`
	val := map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"the real variable-position refusal", gqlerror.List{{Message: `Variable "$role" of type "MemoryShareRole" used in position expecting type "MemoryShareRole!".`, Extensions: val}}, true},
		{"variable position, another variable", gqlerror.List{{Message: `Variable "$endsAt" of type "DateTime" used in position expecting type "DateTime!".`, Extensions: val}}, false},
		{"variable position, different types", gqlerror.List{{Message: `Variable "$role" of type "String" used in position expecting type "MemoryShareRole!".`, Extensions: val}}, false},
		{"variable position, not a non-null expectation", gqlerror.List{{Message: `Variable "$role" of type "MemoryShareRole" used in position expecting type "MemoryShareRole".`, Extensions: val}}, false},
		{"the refusal", gqlerror.List{{Message: msg, Extensions: val}}, true},
		{"no code", gqlerror.List{{Message: msg}}, true},
		{"mixed envelope", gqlerror.List{{Message: msg, Extensions: val}, {Message: "boom", Extensions: val}}, false},
		{"other argument", gqlerror.List{{Message: `Field "f" argument "endsAt" of type "DateTime!" is required, but it was not provided.`, Extensions: val}}, false},
		{"not required", gqlerror.List{{Message: `Unknown argument "role" on field "Mutation.updateMemoryShareRole".`, Extensions: val}}, false},
		{"a resolver error with a path", gqlerror.List{{Message: msg, Path: ast.Path{ast.PathName("updateMemoryShareRole")}, Extensions: val}}, false},
		{"another code", gqlerror.List{{Message: msg, Extensions: map[string]any{"code": "BAD_USER_INPUT"}}}, false},
		{"not a graphql error", errors.New(msg), false},
	}
	for _, c := range cases {
		if got := IsRequiredArgumentMissing(c.err, "role"); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
