package api

import (
	"errors"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// amalit-cli#4233 (F3 and the combined-refusal pin): IsChatTurnRetrievalUnsupported
// is tested directly, not only through the command.

func ct4233Refusal(msg string) *gqlerror.Error {
	return &gqlerror.Error{Message: msg, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}
}

func TestIsChatTurnRetrievalUnsupported4233(t *testing.T) {
	query := ct4233Refusal(`Unknown argument "retrievalQuery" on field "Mutation.runChatTurn".`)
	choice := ct4233Refusal(`Unknown argument "aiConfigChoice" on field "Mutation.runChatTurn".`)
	nullable := ct4233Refusal(`Variable "$userMessage" of type "String" used in position expecting type "String!".`)
	withPath := ct4233Refusal(`Unknown argument "retrievalQuery" on field "Mutation.runChatTurn".`)
	withPath.Path = ast.Path{ast.PathName("runChatTurn")}
	otherCode := &gqlerror.Error{Message: `Unknown argument "retrievalQuery" on field "Mutation.runChatTurn".`, Extensions: map[string]any{"code": "INTERNAL_SERVER_ERROR"}}
	unrelated := ct4233Refusal(`Cannot query field "nope" on type "Mutation".`)

	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"the retrieval refusal alone", gqlerror.List{query}, true},
		{"a single error, not a list", query, true},
		{"with the older refusals (combined)", gqlerror.List{query, choice, nullable}, true},
		{"with one older refusal", gqlerror.List{choice, query}, true},
		{"only the older refusals names no retrievalQuery", gqlerror.List{choice, nullable}, false},
		{"mixed with an unrelated error", gqlerror.List{query, unrelated}, false},
		{"mixed with a resolver error", gqlerror.List{query, &gqlerror.Error{Message: "boom"}}, false},
		{"a refusal with a path (a resolver ran)", gqlerror.List{withPath}, false},
		{"another code", gqlerror.List{otherCode}, false},
		{"no GraphQL error", errors.New("dial tcp: refused"), false},
		{"an empty list", gqlerror.List{}, false},
		{"nil", nil, false},
		{"a 400 envelope", &graphql.HTTPError{StatusCode: 400, Response: graphql.Response{Errors: gqlerror.List{query}}}, true},
		{"a 400 envelope, combined", &graphql.HTTPError{StatusCode: 400, Response: graphql.Response{Errors: gqlerror.List{query, choice, nullable}}}, true},
		{"a 5xx envelope (the write may have committed)", &graphql.HTTPError{StatusCode: 502, Response: graphql.Response{Errors: gqlerror.List{query}}}, false},
	} {
		if got := IsChatTurnRetrievalUnsupported(tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The options test is the one the retrieval test builds on: it must keep ignoring a
// retrieval-only refusal, so a welcome turn never reports the wrong missing capability.
func TestIsChatTurnOptionsUnsupportedIgnoresRetrievalOnly4233(t *testing.T) {
	query := ct4233Refusal(`Unknown argument "retrievalQuery" on field "Mutation.runChatTurn".`)
	choice := ct4233Refusal(`Unknown argument "aiConfigChoice" on field "Mutation.runChatTurn".`)
	if IsChatTurnOptionsUnsupported(gqlerror.List{query}) {
		t.Error("a retrieval-only refusal is not an options refusal")
	}
	if IsChatTurnOptionsUnsupported(gqlerror.List{choice, query}) {
		t.Error("a mix with the retrieval refusal is not an options refusal")
	}
	if !IsChatTurnOptionsUnsupported(gqlerror.List{choice}) {
		t.Error("the options refusal alone must still be recognised")
	}
}
