package api

import (
	"errors"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

func TestIsSortUnsupported(t *testing.T) {
	validation := func(msg string) *gqlerror.Error {
		return &gqlerror.Error{Message: msg, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}
	}
	arg := validation(`Unknown argument "sort" on field "Query.agentTasksPage".`)
	typ := validation(`Unknown type "AssetSortInput".`)
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"tasks argument":          {gqlerror.List{arg}, true},
		"assets argument":         {gqlerror.List{validation(`Unknown argument "sort" on field "Query.assets".`)}, true},
		"memoryAssets argument":   {gqlerror.List{validation(`Unknown argument "sort" on field "Query.memoryAssets".`)}, true},
		"input type":              {gqlerror.List{typ}, true},
		"field enum type":         {gqlerror.List{validation(`Unknown type "AgentTaskSortField".`)}, true},
		"both":                    {gqlerror.List{arg, typ}, true},
		"HTTP 400 envelope":       {&graphql.HTTPError{StatusCode: 400, Response: graphql.Response{Errors: gqlerror.List{arg}}}, true},
		"HTTP 502 envelope":       {&graphql.HTTPError{StatusCode: 502, Response: graphql.Response{Errors: gqlerror.List{arg}}}, false},
		"another argument":        {gqlerror.List{validation(`Unknown argument "first" on field "Query.assets".`)}, false},
		"sort on another field":   {gqlerror.List{validation(`Unknown argument "sort" on field "Query.sessions".`)}, false},
		"another type":            {gqlerror.List{validation(`Unknown type "Other".`)}, false},
		"beside a resolver error": {gqlerror.List{arg, {Message: "x", Extensions: map[string]any{"code": "FORBIDDEN"}}}, false},
		"a refused sort":          {gqlerror.List{{Message: "sort names a field twice", Extensions: map[string]any{"code": "BAD_USER_INPUT"}}}, false},
		"with a path":             {gqlerror.List{{Message: arg.Message, Extensions: arg.Extensions, Path: ast.Path{ast.PathName("x")}}}, false},
		"not a graphql envelope":  {errors.New(arg.Message), false},
		"nil":                     {nil, false},
	} {
		if got := IsSortUnsupported(tc.err); got != tc.want {
			t.Errorf("%s: got %t, want %t", name, got, tc.want)
		}
	}
}
