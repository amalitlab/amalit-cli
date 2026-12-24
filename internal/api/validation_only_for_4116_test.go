package api

import (
	"testing"

	"github.com/vektah/gqlparser/v2/gqlerror"
)

// cli#4420: the pre-fold revoke step and its four literal-name documents are gone
// (the server dropped WORKERS_STAFF and APP_MEMBERS, hadron-server#6242). What stays
// is the generic reading of a static enum-value refusal by IsGraphQLValidationOnlyFor,
// which other commands use.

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
