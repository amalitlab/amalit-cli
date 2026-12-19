package api

import (
	"os"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"

	"github.com/hadron-memory/hadron-cli/internal/api/gen"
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
			errs := validateSDL3695(t, dropped, tc.doc)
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
	schema, perr := gqlparser.LoadSchema(&ast.Source{Name: "schema.graphql", Input: sdl})
	if perr != nil {
		t.Fatalf("schema does not load: %v", perr)
	}
	doc, qerr := parser.ParseQuery(&ast.Source{Name: "op", Input: operation})
	if qerr != nil {
		t.Fatalf("operation does not parse: %v", qerr)
	}
	return validator.Validate(schema, doc)
}

// dropEnumValue3695 rebuilds one enum block of the SDL without one value (the
// values' doc strings are dropped with the block: they are not schema).
func dropEnumValue3695(t *testing.T, sdl, enum, value string) string {
	t.Helper()
	start := strings.Index(sdl, "enum "+enum+" {")
	if start < 0 {
		t.Fatalf("no enum %s in the snapshot", enum)
	}
	end := start + strings.Index(sdl[start:], "\n}") + 2
	var kept []string
	found := false
	for _, line := range strings.Split(sdl[start:end], "\n") {
		v := strings.TrimSpace(line)
		if v == "" || strings.ContainsAny(v, " {}\"") {
			continue
		}
		if v == value {
			found = true
			continue
		}
		kept = append(kept, "  "+v)
	}
	if !found || len(kept) == 0 {
		t.Fatalf("enum %s has no value %s (kept %v)", enum, value, kept)
	}
	return sdl[:start] + "enum " + enum + " {\n" + strings.Join(kept, "\n") + "\n}" + sdl[end:]
}
