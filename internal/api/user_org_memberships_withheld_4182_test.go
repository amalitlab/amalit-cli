package api

import (
	"errors"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// hadron-cli#4182: only a server that has the list but predates User.organizationMembershipsWithheld, refusing
// by VALIDATION that field alone, is "a server without the flag"; every other refusal is not.
func TestIsUserOrganizationMembershipsWithheldUnsupported4182(t *testing.T) {
	validation := map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}
	flag := &gqlerror.Error{Message: `Cannot query field "organizationMembershipsWithheld" on type "User".`, Extensions: validation}
	list := &gqlerror.Error{Message: `Cannot query field "organizationMemberships" on type "User".`, Extensions: validation}
	for name, tc := range map[string]struct {
		err        error
		wantNoFlag bool
		wantNoList bool
	}{
		"the flag":                      {gqlerror.List{flag}, true, true},
		"the flag and the list (older)": {gqlerror.List{flag, list}, false, true},
		"the list only":                 {gqlerror.List{list}, false, true},
		"another field":                 {gqlerror.List{{Message: `Cannot query field "somethingElse" on type "User".`, Extensions: validation}}, false, false},
		"the flag and another field":    {gqlerror.List{flag, {Message: `Cannot query field "somethingElse" on type "User".`, Extensions: validation}}, false, false},
		"the flag on another type":      {gqlerror.List{{Message: `Cannot query field "organizationMembershipsWithheld" on type "Agent".`, Extensions: validation}}, false, false},
		"same words, business code":     {gqlerror.List{{Message: flag.Message, Extensions: map[string]any{"code": "BAD_USER_INPUT"}}}, false, false},
		"a resolver error with a path":  {gqlerror.List{{Message: flag.Message, Path: ast.Path{ast.PathName("user")}, Extensions: validation}}, false, false},
		"mixed with a business refusal": {gqlerror.List{flag, {Message: "no.", Extensions: map[string]any{"code": "FORBIDDEN"}}}, false, false},
		"plain text":                    {errors.New(flag.Message), false, false},
		"nil":                           {nil, false, false},
	} {
		if got := IsUserOrganizationMembershipsWithheldUnsupported(tc.err); got != tc.wantNoFlag {
			t.Errorf("%s: no-flag got %v, want %v", name, got, tc.wantNoFlag)
		}
		if got := IsUserOrganizationMembershipsUnsupported(tc.err); got != tc.wantNoList {
			t.Errorf("%s: no-list got %v, want %v", name, got, tc.wantNoList)
		}
	}
}
