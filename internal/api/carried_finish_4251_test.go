package api

import (
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// cli#4251: the two predicates of the carried finish and the read, each against the answers that must and must not
// count. The concealed coercion refusal names no input, so it is not "the server is old" (the P2 of the #4248 review).
func carriedErr4251(message, code string, path ...string) error {
	e := &gqlerror.Error{Message: message, Extensions: map[string]any{"code": code}}
	for _, name := range path {
		e.Path = append(e.Path, ast.PathName(name))
	}
	return gqlerror.List{e}
}

const (
	namedField4251 = `Variable "$result" got invalid value { outcome: "succeeded", carriedWords: "x" }; Field "carriedWords" is not defined by type "AgentTaskResultInput".`
	otherField4251 = `Variable "$result" got invalid value { outcome: "succeeded", other: "x" }; Field "other" is not defined by type "AgentTaskResultInput".`
)

func TestCarriedFinishPredicates4251(t *testing.T) {
	tests := []struct {
		name                          string
		err                           error
		unsupported, refused, readOld bool
	}{
		{"carriedWords named as unknown", carriedErr4251(namedField4251, "BAD_USER_INPUT"), true, false, false},
		{"another field named as unknown", carriedErr4251(otherField4251, "BAD_USER_INPUT"), false, false, false},
		{"the concealed coercion refusal", carriedErr4251("Invalid GraphQL variable input.", "BAD_USER_INPUT"), false, true, false},
		{"the concealed text under another code", carriedErr4251("Invalid GraphQL variable input.", "FORBIDDEN"), false, false, false},
		{"the concealed text on a field path", carriedErr4251("Invalid GraphQL variable input.", "BAD_USER_INPUT", "finishAgentTask"), false, false, false},
		{"not the assignee", carriedErr4251("Only the assignee may finish this task", "TASK_NOT_ASSIGNEE"), false, false, false},
		{"the read by validation, carriedWords", carriedErr4251(`Cannot query field "carriedWords" on type "AgentTaskResult".`, "GRAPHQL_VALIDATION_FAILED"), false, false, true},
		{"the read by validation, another field", carriedErr4251(`Cannot query field "somethingElse" on type "AgentTaskResult".`, "GRAPHQL_VALIDATION_FAILED"), false, false, false},
		{"no error list", nil, false, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsCarriedFinishUnsupported(tc.err); got != tc.unsupported {
				t.Errorf("IsCarriedFinishUnsupported = %v, want %v", got, tc.unsupported)
			}
			if got := IsCarriedFinishInputRefused(tc.err); got != tc.refused {
				t.Errorf("IsCarriedFinishInputRefused = %v, want %v", got, tc.refused)
			}
			if got := IsCarriedReadUnsupported(tc.err); got != tc.readOld {
				t.Errorf("IsCarriedReadUnsupported = %v, want %v", got, tc.readOld)
			}
		})
	}
}
