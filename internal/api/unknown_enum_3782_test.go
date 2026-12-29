package api

import (
	"errors"
	"fmt"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

func TestIsUnknownEnumValue3782(t *testing.T) {
	msg := `Variable "$input" got invalid value "draft_held" at "input.reports[0].reason"; Value "draft_held" does not exist in "WorkerTerminalReason" enum.`
	bad := func(m string, code string) error {
		return gqlerror.List{&gqlerror.Error{Message: m, Extensions: map[string]any{"code": code}}}
	}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"the old server's refusal", bad(msg, "BAD_USER_INPUT"), true},
		{"another value", bad(`Value "other" does not exist in "WorkerTerminalReason" enum.`, "BAD_USER_INPUT"), false},
		{"another enum", bad(`Value "draft_held" does not exist in "WorkerTerminalState" enum.`, "BAD_USER_INPUT"), false},
		{"a resolver error", bad(msg, "INTERNAL_SERVER_ERROR"), false},
		{"plain", errors.New(msg), false},
		{"a path (a resolver-time error)", gqlerror.List{&gqlerror.Error{Message: msg, Path: ast.Path{ast.PathName("setHostWorkerTerminals")}, Extensions: map[string]any{"code": "BAD_USER_INPUT"}}}, false},
		{"several errors, all the refusal", gqlerror.List{bad(msg, "BAD_USER_INPUT").(gqlerror.List)[0], bad(msg, "BAD_USER_INPUT").(gqlerror.List)[0]}, true},
		{"several errors, one other", gqlerror.List{bad(msg, "BAD_USER_INPUT").(gqlerror.List)[0], bad("boom", "BAD_USER_INPUT").(gqlerror.List)[0]}, false},
		{"an empty code", gqlerror.List{&gqlerror.Error{Message: msg}}, true},
		{"GRAPHQL_VALIDATION_FAILED", bad(msg, "GRAPHQL_VALIDATION_FAILED"), true},
		{"another code", bad(msg, "FORBIDDEN"), false},
		{"wrapped", fmt.Errorf("sending: %w", bad(msg, "BAD_USER_INPUT")), true},
		{"an empty list", gqlerror.List{}, false},
		{"nil", nil, false},
	} {
		if got := IsUnknownEnumValue(tc.err, "WorkerTerminalReason", "draft_held"); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
