package api

import (
	"errors"
	"testing"

	"github.com/vektah/gqlparser/v2/gqlerror"
)

// hadron-cli#3894: only a server that predates the weight refusing by VALIDATION is "an older
// server"; a business refusal, a mixed list or a non-error text is never read as one.
func TestIsWaitingTaskWeightUnsupported3894(t *testing.T) {
	validation := map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}
	arg := func(field string) *gqlerror.Error {
		return &gqlerror.Error{Message: `Unknown argument "waitingTaskWeight" on field "Mutation.` + field + `".`, Extensions: validation}
	}
	selected := &gqlerror.Error{Message: `Cannot query field "waitingTaskWeight" on type "Agent".`, Extensions: validation}
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"create: argument and field":    {gqlerror.List{arg("createAgent"), selected}, true},
		"update: argument and field":    {gqlerror.List{arg("updateAgent"), selected}, true},
		"field only":                    {gqlerror.List{selected}, true},
		"another mutation's argument":   {gqlerror.List{arg("createApp")}, false},
		"another field":                 {gqlerror.List{{Message: `Cannot query field "openTaskLimit" on type "Agent".`, Extensions: validation}}, false},
		"same words, business code":     {gqlerror.List{{Message: selected.Message, Extensions: map[string]any{"code": "BAD_USER_INPUT"}}}, false},
		"same words, no code":           {gqlerror.List{{Message: selected.Message}}, false},
		"mixed with a business refusal": {gqlerror.List{selected, {Message: "no.", Extensions: map[string]any{"code": "FORBIDDEN"}}}, false},
		"plain text":                    {errors.New(selected.Message), false},
		"nil":                           {nil, false},
	} {
		if got := IsWaitingTaskWeightUnsupported(tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}
