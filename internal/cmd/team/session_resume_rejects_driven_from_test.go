package team

import (
	"errors"
	"testing"

	"github.com/vektah/gqlparser/v2/gqlerror"
)

// rejectsExpectedDrivenFrom says a server refused the expectedDrivenFrom input field as unknown, and nothing else (cli#4522).
func TestRejectsExpectedDrivenFrom(t *testing.T) {
	verr := func(msg, code string) error {
		return gqlerror.List{&gqlerror.Error{Message: msg, Extensions: map[string]any{"code": code}}}
	}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"not a graphql error", errors.New("boom"), false},
		{"not defined", verr(`Variable "$input" got invalid value; Field "expectedDrivenFrom" is not defined by type "ResumeSessionInput".`, "BAD_USER_INPUT"), true},
		{"unknown, validation code", verr(`Unknown field "expectedDrivenFrom" on "ResumeSessionInput".`, "GRAPHQL_VALIDATION_FAILED"), true},
		{"another field", verr(`Variable "$input" got invalid value; Field "expectedWorkerRef" is not defined by type "ResumeSessionInput".`, "BAD_USER_INPUT"), false},
		{"the server's own blank refusal", verr(`expectedDrivenFrom must not be blank`, "BAD_USER_INPUT"), false},
		{"a refusal", verr(`live elsewhere`, "SESSION_DRIVEN_ELSEWHERE"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := rejectsExpectedDrivenFrom(tc.err); got != tc.want {
				t.Errorf("rejectsExpectedDrivenFrom = %v, want %v", got, tc.want)
			}
		})
	}
}
