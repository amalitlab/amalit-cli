package api

import (
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// cli#4119: only the validator refusing the appWorkerGrants field (and the two
// types the document names) is read as "the server lacks the read".
func TestIsAppWorkerGrantsReadGone4119(t *testing.T) {
	v := func(msg string) *gqlerror.Error {
		return &gqlerror.Error{Message: msg, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}
	}
	field := v(`Cannot query field "appWorkerGrants" on type "Query".`)
	pathed := v(`Cannot query field "appWorkerGrants" on type "Query".`)
	pathed.Path = ast.Path{ast.PathName("appWorkerGrants")}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"the field", gqlerror.List{field}, true},
		{"the field with the validator's suggestion", gqlerror.List{v(`Cannot query field "appWorkerGrants" on type "Query". Did you mean "appGrants"?`)}, true},
		{"the field and both types", gqlerror.List{v(`Unknown type "AppGrantName".`), v(`Unknown type "AppGrantState".`), field}, true},
		{"a type alone is not the field", gqlerror.List{v(`Unknown type "AppGrantState".`)}, false},
		{"a server with the field but no state argument", gqlerror.List{v(`Unknown argument "state" on field "Query.appWorkerGrants".`)}, false},
		{"a server with the field but no AppGrantState type", gqlerror.List{v(`Unknown type "AppGrantState".`), v(`Unknown argument "state" on field "Query.appWorkerGrants".`)}, false},
		{"an enum value the server does not have", gqlerror.List{v(`Value "WORKERS_STAFF" does not exist in "AppGrantName" enum.`)}, false},
		{"the field plus an unrelated refusal", gqlerror.List{field, v(`Unknown argument "state" on field "Query.appWorkerGrants".`)}, false},
		{"the field with a path", gqlerror.List{pathed}, false},
		{"another code", gqlerror.List{{Message: field.Message, Extensions: map[string]any{"code": "FORBIDDEN"}}}, false},
		{"a 5xx", &graphql.HTTPError{StatusCode: 502, Response: graphql.Response{Errors: gqlerror.List{field}}}, false},
		{"no errors", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsAppWorkerGrantsReadGone(tc.err); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
