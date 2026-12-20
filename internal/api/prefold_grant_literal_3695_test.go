package api

import (
	"os"
	"testing"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// cli#3695: `team grant rm` revokes a pre-fold AppGrant row of WORKERS_STAFF or
// APP_MEMBERS through documents that name the value as a literal. Once
// hadron-server drops the value from AppGrantName (#6159), the document must be
// refused STATICALLY, naming the value, which is the one answer the command reads
// as "no such row can exist"; a variable would be redacted to the concealed
// BAD_USER_INPUT (findings:new-enum-variable-coercion-hides-schema-skew).
// The operations tested are the generated ones, the bytes actually sent.
func TestPreFoldGrantDocumentsFailStaticallyWithoutTheName3695(t *testing.T) {
	sdl, err := os.ReadFile("../../schema/schema.graphql")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ op, doc, name string }{
		{"TeamPreFoldGrantRmWorkersStaff", gen.TeamPreFoldGrantRmWorkersStaff_Operation, "WORKERS_STAFF"},
		{"TeamPreFoldGrantRmWorkersStaffInstructed", gen.TeamPreFoldGrantRmWorkersStaffInstructed_Operation, "WORKERS_STAFF"},
		{"TeamPreFoldGrantRmAppMembers", gen.TeamPreFoldGrantRmAppMembers_Operation, "APP_MEMBERS"},
		{"TeamPreFoldGrantRmAppMembersInstructed", gen.TeamPreFoldGrantRmAppMembersInstructed_Operation, "APP_MEMBERS"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			if errs := validateSDL3695(t, string(sdl), tc.doc); len(errs) != 0 {
				t.Fatalf("does not validate against the snapshot: %v", errs)
			}
			// The snapshot's AppGrantName with the value removed: the schema the
			// enum change produces.
			dropped := dropEnumValue3695(t, string(sdl), "AppGrantName", tc.name)
			errs := validateSchema3695(t, dropped, tc.doc)
			if len(errs) == 0 {
				t.Fatal("still validates once AppGrantName has dropped the name: the refusal would come at execution, concealed")
			}
			for _, e := range errs {
				e.Extensions = map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}
			}
			if !IsGraphQLValidationOnlyFor(errs, tc.name) {
				t.Fatalf("the static refusal is not read as the dropped name: %v", errs)
			}
		})
	}
}

func validateSDL3695(t *testing.T, sdl, operation string) gqlerror.List {
	t.Helper()
	return validateSchema3695(t, loadSchema3695(t, sdl), operation)
}

func loadSchema3695(t *testing.T, sdl string) *ast.Schema {
	t.Helper()
	schema, perr := gqlparser.LoadSchema(&ast.Source{Name: "schema.graphql", Input: sdl})
	if perr != nil {
		t.Fatalf("schema does not load: %v", perr)
	}
	return schema
}

func validateSchema3695(t *testing.T, schema *ast.Schema, operation string) gqlerror.List {
	t.Helper()
	doc, qerr := parser.ParseQuery(&ast.Source{Name: "op", Input: operation})
	if qerr != nil {
		t.Fatalf("operation does not parse: %v", qerr)
	}
	return validator.Validate(schema, doc)
}

// dropEnumValue3695 loads the SDL and removes one value from one enum in the
// parsed schema (cli#4116 item 1): it edits the definition, never the text, so
// a description line or a directive can't be taken for a value.
func dropEnumValue3695(t *testing.T, sdl, enum, value string) *ast.Schema {
	t.Helper()
	schema := loadSchema3695(t, sdl)
	def := schema.Types[enum]
	if def == nil || def.Kind != ast.Enum {
		t.Fatalf("no enum %s in the snapshot", enum)
	}
	kept := make(ast.EnumValueList, 0, len(def.EnumValues))
	for _, v := range def.EnumValues {
		if v.Name != value {
			kept = append(kept, v)
		}
	}
	if len(kept) != len(def.EnumValues)-1 || len(kept) == 0 {
		t.Fatalf("enum %s has no value %s", enum, value)
	}
	edited := *def
	edited.EnumValues = kept
	schema.Types[enum] = &edited
	return schema
}

// cli#4116 item 2: the pre-fold tolerance reads a static refusal by its code and
// the quoted value, not by one server's wording. gqlparser (this test's
// validator) and graphql-js (hadron-server's) phrase it differently; both are
// the refusal of that value, and neither is the refusal of the other value.
func TestPreFoldToleranceReadsEitherServersWording4116(t *testing.T) {
	for _, tc := range []struct{ name, message string }{
		{"gqlparser", `Value "WORKERS_STAFF" does not exist in "AppGrantName!" enum.`},
		{"graphql-js", `Value "WORKERS_STAFF" does not exist in "AppGrantName" enum.`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := gqlerror.List{{Message: tc.message, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}}
			if !IsGraphQLValidationOnlyFor(errs, "WORKERS_STAFF") {
				t.Fatalf("not read as the refusal of WORKERS_STAFF: %q", tc.message)
			}
			if IsGraphQLValidationOnlyFor(errs, "APP_MEMBERS") {
				t.Fatalf("read as the refusal of APP_MEMBERS: %q", tc.message)
			}
		})
	}
}

// cli#4125 item 3: the same sentence is the refusal only under the validation
// code. With no code, or another code, it is some other failure that happens to
// quote the value, and the pre-fold tolerance must not swallow it.
func TestPreFoldToleranceNeedsTheValidationCode4125(t *testing.T) {
	message := `Value "WORKERS_STAFF" does not exist in "AppGrantName" enum.`
	for _, tc := range []struct {
		name       string
		extensions map[string]any
	}{
		{"no extensions", nil},
		{"no code", map[string]any{}},
		{"another code", map[string]any{"code": "FORBIDDEN"}},
		{"bad user input", map[string]any{"code": "BAD_USER_INPUT"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := gqlerror.List{{Message: message, Extensions: tc.extensions}}
			if IsGraphQLValidationOnlyFor(errs, "WORKERS_STAFF") {
				t.Fatalf("read as the refusal of WORKERS_STAFF: %v", tc.extensions)
			}
		})
	}
}
