package api

import (
	"errors"
	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"testing"
)

func TestUnknownQueryField1554(t *testing.T) {
	field := "specBacklinksPage"
	unknown := func() *gqlerror.Error {
		return &gqlerror.Error{Message: `Cannot query field "specBacklinksPage" on type "Query". Did you mean "specBacklinks"?`, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}
	}
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"exact", gqlerror.List{unknown()}, true},
		{"missing extension code", gqlerror.List{{Message: unknown().Message}}, true},
		{"http400 missing extension code", &graphql.HTTPError{StatusCode: 400, Response: graphql.Response{Errors: gqlerror.List{{Message: unknown().Message}}}}, true},
		{"http400", &graphql.HTTPError{StatusCode: 400, Response: graphql.Response{Errors: gqlerror.List{unknown()}}}, true},
		{"http500", &graphql.HTTPError{StatusCode: 500, Response: graphql.Response{Errors: gqlerror.List{unknown()}}}, false},
		{"http partial", &graphql.HTTPError{StatusCode: 400, Response: graphql.Response{Errors: gqlerror.List{unknown()}, Data: map[string]any{"specBacklinksPage": nil}}}, false},
		{"plain prose", errors.New(unknown().Message), false},
		{"mixed", gqlerror.List{unknown(), {Message: "denied", Extensions: map[string]any{"code": "FORBIDDEN"}}}, false},
		{"null entry", gqlerror.List{unknown(), nil}, false},
		{"wrong field", gqlerror.List{{Message: `Cannot query field "specBacklinksPageExtra" on type "Query".`, Extensions: unknown().Extensions}}, false},
		{"generic validation", gqlerror.List{{Message: `bad "specBacklinksPage" selection`, Extensions: unknown().Extensions}}, false},
		{"wrong type", gqlerror.List{{Message: `Cannot query field "specBacklinksPage" on type "Mutation".`, Extensions: unknown().Extensions}}, false},
		{"permission prose", gqlerror.List{{Message: unknown().Message, Extensions: map[string]any{"code": "FORBIDDEN"}}}, false},
		{"resolver path", gqlerror.List{{Message: unknown().Message, Extensions: unknown().Extensions, Path: ast.Path{ast.PathName(field)}}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("unknown-field classifier panicked: %v", p)
				}
			}()
			if got := IsUnknownQueryField(tt.err, field); got != tt.want {
				t.Fatalf("got=%v", got)
			}
		})
	}
}

// amalit-cli#4664: a server that lacks a mutation answers graphql-js validation with the field error AND one
// `Unknown type "<T>".` for each of the operation's own variable types the server does not know, so the real shape of an
// older server is several errors, not one. The caller names those types. The fixture is the answer graphql 16.13.1's
// validate() gives for a document with variable types against a schema that lacks them and the field (Jake's check in
// the issue): the type errors first, then the field error.
func TestUnknownTypeFieldWithInputs4664(t *testing.T) {
	ext := map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}
	field := gqlerror.Error{Message: `Cannot query field "setHostResetContext" on type "Mutation".`, Extensions: ext}
	input := gqlerror.Error{Message: `Unknown type "SetHostResetContextInput".`, Extensions: ext}
	instr := gqlerror.Error{Message: `Unknown type "ActInstructionInput".`, Extensions: ext}
	hint := gqlerror.Error{Message: `Unknown type "SetHostResetContextInput". Did you mean "SetHostWorkerAvailabilityInput"?`, Extensions: ext}
	other := gqlerror.Error{Message: `Unknown type "SomethingElse".`, Extensions: ext}
	types := []string{"SetHostResetContextInput", "ActInstructionInput"}
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"real two-error shape", gqlerror.List{&input, &field}, true},
		{"real three-error shape (instructed)", gqlerror.List{&input, &instr, &field}, true},
		{"field error first", gqlerror.List{&field, &input}, true},
		{"with a did-you-mean suffix", gqlerror.List{&hint, &field}, true},
		{"the field error alone still counts", gqlerror.List{&field}, true},
		{"an unknown type alone is not the door", gqlerror.List{&input}, false},
		{"a type the caller did not name", gqlerror.List{&other, &field}, false},
		{"a longer type name than the one named", gqlerror.List{{Message: `Unknown type "SetHostResetContextInputX".`, Extensions: ext}, &field}, false},
		{"unknown type with another code", gqlerror.List{{Message: input.Message, Extensions: map[string]any{"code": "FORBIDDEN"}}, &field}, false},
		{"prose in a plain error", errors.New(input.Message + " " + field.Message), false},
		{"mixed with a real refusal", gqlerror.List{&input, &field, {Message: "denied", Extensions: map[string]any{"code": "FORBIDDEN"}}}, false},
		{"http 500", &graphql.HTTPError{StatusCode: 500, Response: graphql.Response{Errors: gqlerror.List{&input, &field}}}, false},
		{"http 400", &graphql.HTTPError{StatusCode: 400, Response: graphql.Response{Errors: gqlerror.List{&input, &field}}}, true},
		{"a null entry", gqlerror.List{&input, &field, nil}, false},
		{"prose that only contains the field error", gqlerror.List{{Message: `the server said: ` + field.Message, Extensions: ext}}, false},
		{"prose that only contains the type error", gqlerror.List{{Message: `the server said: ` + input.Message, Extensions: ext}, &field}, false},
		{"a resolver path", gqlerror.List{{Message: input.Message, Extensions: ext, Path: ast.Path{ast.PathName("x")}}, &field}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsUnknownTypeFieldWithInputs(tt.err, "Mutation", "setHostResetContext", types...); got != tt.want {
				t.Fatalf("got=%v want %v", got, tt.want)
			}
		})
	}
	// Without naming the types the old rule holds: the extra error is not accepted.
	if IsUnknownTypeField(gqlerror.List{&input, &field}, "Mutation", "setHostResetContext") {
		t.Fatal("IsUnknownTypeField is unchanged: it accepts only the field error")
	}
}
