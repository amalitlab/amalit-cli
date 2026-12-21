package api

import (
	"errors"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// hadron-cli#3921: only a server that predates User.organizationMemberships refusing by VALIDATION is "an
// older server"; a business refusal, another field, a resolver error or a mixed list is never read as one.
func TestIsUserOrganizationMembershipsUnsupported3921(t *testing.T) {
	validation := map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}
	rejected := &gqlerror.Error{Message: `Cannot query field "organizationMemberships" on type "User".`, Extensions: validation}
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"the field":                     {gqlerror.List{rejected}, true},
		"the field twice":               {gqlerror.List{rejected, rejected}, true},
		"another field":                 {gqlerror.List{{Message: `Cannot query field "somethingElse" on type "User".`, Extensions: validation}}, false},
		"the field on another type":     {gqlerror.List{{Message: `Cannot query field "organizationMemberships" on type "Agent".`, Extensions: validation}}, false},
		"same words, business code":     {gqlerror.List{{Message: rejected.Message, Extensions: map[string]any{"code": "BAD_USER_INPUT"}}}, false},
		"same words, no code":           {gqlerror.List{{Message: rejected.Message}}, false},
		"a resolver error with a path":  {gqlerror.List{{Message: rejected.Message, Path: ast.Path{ast.PathName("user")}, Extensions: validation}}, false},
		"mixed with a business refusal": {gqlerror.List{rejected, {Message: "no.", Extensions: map[string]any{"code": "FORBIDDEN"}}}, false},
		"mixed with another rejected":   {gqlerror.List{rejected, {Message: `Cannot query field "authContext" on type "Query".`, Extensions: validation}}, false},
		"plain text":                    {errors.New(rejected.Message), false},
		"nil":                           {nil, false},
	} {
		if got := IsUserOrganizationMembershipsUnsupported(tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}
