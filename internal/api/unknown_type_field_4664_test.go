package api

import (
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// cli#4664. The fixture is the real answer of an older server: graphql 16.13.1 `validate` against a schema without the
// field, for an operation declaring `$input: ReportHostSessionModelInput!`, returns the unknown input type and the
// unknown field as two errors with no path. Each "red against" line names the mutant of IsUnknownTypeField that the
// row fails.
func TestIsUnknownTypeFieldTwoErrorOlderServer4664(t *testing.T) {
	ext := map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}
	unknownType := func(name string) *gqlerror.Error {
		return &gqlerror.Error{Message: `Unknown type "` + name + `".`, Extensions: ext}
	}
	field := func() *gqlerror.Error {
		return &gqlerror.Error{Message: `Cannot query field "reportHostSessionModel" on type "Mutation".`, Extensions: ext}
	}
	const in = "ReportHostSessionModelInput"
	http400 := func(l gqlerror.List) error {
		return &graphql.HTTPError{StatusCode: 400, Response: graphql.Response{Errors: l}}
	}
	for _, tt := range []struct {
		name  string
		err   error
		types []string
		want  bool
	}{
		{"real shape, type first", gqlerror.List{unknownType(in), field()}, []string{in}, true},
		{"real shape, field first", gqlerror.List{field(), unknownType(in)}, []string{in}, true},
		{"real shape over HTTP 400", http400(gqlerror.List{unknownType(in), field()}), []string{in}, true},
		{"missing extension code", gqlerror.List{{Message: unknownType(in).Message}, {Message: field().Message}}, []string{in}, true},
		{"single-error stub still passes", gqlerror.List{field()}, nil, true},
		{"single-error stub, input type named", gqlerror.List{field()}, []string{in}, true},
		// red against accepting an Unknown type for any name
		{"unrelated Unknown type", gqlerror.List{unknownType("SomethingElse"), field()}, []string{in}, false},
		// red against ignoring the caller's names (no names passed: the Unknown type is not allowed)
		{"Unknown type, no names passed", gqlerror.List{unknownType(in), field()}, nil, false},
		// red against dropping the "field error must be present" rule
		{"Unknown type alone", gqlerror.List{unknownType(in)}, []string{in}, false},
		// red against accepting a mixed third error
		{"third error", gqlerror.List{unknownType(in), field(), {Message: "denied", Extensions: map[string]any{"code": "FORBIDDEN"}}}, []string{in}, false},
		{"third error, same code", gqlerror.List{unknownType(in), field(), {Message: "something else", Extensions: ext}}, []string{in}, false},
		// red against accepting prose that mentions an Unknown type
		{"prose", gqlerror.List{{Message: `the sweep says Unknown type "` + in + `".`, Extensions: ext}, field()}, []string{in}, false},
		// red against dropping the path check, on the new error and on the old one
		{"path on Unknown type", gqlerror.List{{Message: unknownType(in).Message, Extensions: ext, Path: ast.Path{ast.PathName("input")}}, field()}, []string{in}, false},
		{"path on field error", gqlerror.List{unknownType(in), {Message: field().Message, Extensions: ext, Path: ast.Path{ast.PathName("x")}}}, []string{in}, false},
		// red against dropping the extension-code check on the new error
		{"other code on Unknown type", gqlerror.List{{Message: unknownType(in).Message, Extensions: map[string]any{"code": "FORBIDDEN"}}, field()}, []string{in}, false},
		// red against dropping the HTTP rules
		{"HTTP 500", &graphql.HTTPError{StatusCode: 500, Response: graphql.Response{Errors: gqlerror.List{unknownType(in), field()}}}, []string{in}, false},
		{"HTTP 400 with data", &graphql.HTTPError{StatusCode: 400, Response: graphql.Response{Errors: gqlerror.List{unknownType(in), field()}, Data: map[string]any{"x": nil}}}, []string{in}, false},
		// red against dropping the null refusal
		{"null entry", gqlerror.List{unknownType(in), nil, field()}, []string{in}, false},
		{"wrong field", gqlerror.List{unknownType(in), {Message: `Cannot query field "other" on type "Mutation".`, Extensions: ext}}, []string{in}, false},
		{"wrong type", gqlerror.List{unknownType(in), {Message: `Cannot query field "reportHostSessionModel" on type "Query".`, Extensions: ext}}, []string{in}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsUnknownTypeField(tt.err, "Mutation", "reportHostSessionModel", tt.types...); got != tt.want {
				t.Fatalf("got=%v want=%v", got, tt.want)
			}
		})
	}
}
