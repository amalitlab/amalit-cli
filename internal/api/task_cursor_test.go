package api

import (
	"errors"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

func TestIsAgentTasksCursorUnsupported(t *testing.T) {
	validation := func(msg string) *gqlerror.Error {
		return &gqlerror.Error{Message: msg, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}
	}
	arg := validation(`Unknown argument "after" on field "Query.agentTasksPage".`)
	field := validation(`Cannot query field "nextCursor" on type "AgentTaskPage".`)
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"argument":                {gqlerror.List{arg}, true},
		"field":                   {gqlerror.List{field}, true},
		"both":                    {gqlerror.List{arg, field}, true},
		"another field too":       {gqlerror.List{field, validation(`Cannot query field "hasMore" on type "AgentTaskPage".`)}, true},
		"only another field":      {gqlerror.List{validation(`Cannot query field "hasMore" on type "AgentTaskPage".`)}, false},
		"beside a resolver error": {gqlerror.List{field, {Message: "x", Extensions: map[string]any{"code": "FORBIDDEN"}}}, false},
		"same field, other type":  {gqlerror.List{validation(`Cannot query field "nextCursor" on type "Other".`)}, false},
		"other argument":          {gqlerror.List{validation(`Unknown argument "first" on field "Query.agentTasksPage".`)}, false},
		"refused cursor":          {gqlerror.List{{Message: `BAD_USER_INPUT: the after cursor`, Extensions: map[string]any{"code": "BAD_USER_INPUT"}}}, false},
		"with a path":             {gqlerror.List{{Message: arg.Message, Extensions: arg.Extensions, Path: ast.Path{ast.PathName("x")}}}, false},
		"not a graphql envelope":  {errors.New(arg.Message), false},
		"nil":                     {nil, false},
	} {
		if got := IsAgentTasksCursorUnsupported(tc.err); got != tc.want {
			t.Errorf("%s: got %t, want %t", name, got, tc.want)
		}
	}
}
