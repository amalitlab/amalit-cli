package team

import (
	"testing"

	"github.com/Khan/genqlient/graphql"
)

// cli#4317 (BLIND F1 on #4314): the gate that lets the dry run's read carry the
// worker session decides on the operation name and the selected fields.
func TestMatchPreviewRequestGate4317(t *testing.T) {
	const op = matchPreviewOp
	q := func(body string) *graphql.Request {
		return &graphql.Request{OpName: op, Query: "query " + op + " { " + body + " }"}
	}
	for name, tc := range map[string]struct {
		req  *graphql.Request
		want bool
	}{
		"the preview read":      {q("previewAgentTaskMatch { takenAt }"), true},
		"nil":                   {nil, false},
		"another operation":     {&graphql.Request{OpName: "Other", Query: "query Other { previewAgentTaskMatch { takenAt } }"}, false},
		"a mutation":            {&graphql.Request{OpName: op, Query: "mutation " + op + " { previewAgentTaskMatch { takenAt } }"}, false},
		"an extra root field":   {q("previewAgentTaskMatch { takenAt } nodes { id }"), false},
		"another root field":    {q("nodes { id }"), false},
		"a fragment spread":     {&graphql.Request{OpName: op, Query: "query " + op + " { ...F } fragment F on Query { previewAgentTaskMatch { takenAt } }"}, false},
		"an inline fragment":    {q("... on Query { previewAgentTaskMatch { takenAt } }"), false},
		"an unparsable query":   {&graphql.Request{OpName: op, Query: "query " + op + " {"}, false},
		"the operation missing": {&graphql.Request{OpName: op, Query: "query Other { previewAgentTaskMatch { takenAt } }"}, false},
		"an alias of the field": {q("x: previewAgentTaskMatch { takenAt }"), true},
		"a spoofing alias":      {q("previewAgentTaskMatch: nodes { id }"), false},
		"two operations":        {&graphql.Request{OpName: op, Query: "query " + op + " { previewAgentTaskMatch { takenAt } } mutation Other { createNode { id } }"}, true},
		"the other of two":      {&graphql.Request{OpName: "Other", Query: "query " + op + " { previewAgentTaskMatch { takenAt } } query Other { nodes { id } }"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := matchPreviewRequest(tc.req); got != tc.want {
				t.Fatalf("matchPreviewRequest = %v, want %v", got, tc.want)
			}
		})
	}
}
