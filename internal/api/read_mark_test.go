package api

import (
	"errors"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

func TestIsReadMarkUnsupported(t *testing.T) {
	val := func(msg string) *gqlerror.Error {
		return &gqlerror.Error{Message: msg, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}
	}
	mark := val(`Cannot query field "readMark" on type "TeamChatMessagesPage".`)
	arg := val(`Unknown argument "advanceReadState" on field "Query.teamChatMessages".`)
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"readMark alone":                    {gqlerror.List{mark}, true},
		"readMark with the older argument":  {gqlerror.List{mark, arg}, true},
		"the argument alone":                {gqlerror.List{arg}, false},
		"another field too":                 {gqlerror.List{mark, val(`Cannot query field "items" on type "TeamChatMessagesPage".`)}, false},
		"another field only":                {gqlerror.List{val(`Cannot query field "items" on type "TeamChatMessagesPage".`)}, false},
		"readMark from a resolver (a path)": {gqlerror.List{{Message: mark.Message, Path: ast.Path{ast.PathName("teamChatMessages")}, Extensions: mark.Extensions}}, false},
		"readMark, another code":            {gqlerror.List{{Message: mark.Message, Extensions: map[string]any{"code": "INTERNAL_SERVER_ERROR"}}}, false},
		"not a GraphQL error":               {errors.New("boom"), false},
		"nil":                               {nil, false},
	} {
		if got := IsReadMarkUnsupported(tc.err); got != tc.want {
			t.Errorf("%s: got %v want %v", name, got, tc.want)
		}
	}
}
