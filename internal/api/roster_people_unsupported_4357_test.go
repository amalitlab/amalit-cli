package api

import (
	"errors"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// cli#4357 (BLIND P2, LOCAL P3): RosterPeopleUnsupported is the one rejection the roster tolerates. A pre-hadron-server#7905
// server answers the unknown fields with a validation error; that error is skew at HTTP 200 and at 400 (the status a
// validation failure travels in), and is NOT skew in a 5xx (a gateway can wrap a body after the server acted), with a
// path, mixed with another error, for another type or field, or when it is not a GraphQL envelope at all.
func TestRosterPeopleUnsupportedTable4357(t *testing.T) {
	field := func(name, typ string) *gqlerror.Error {
		return &gqlerror.Error{Message: `Cannot query field "` + name + `" on type "` + typ + `".`, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}
	}
	three := gqlerror.List{field("people", "TeamRoster"), field("peopleTotal", "TeamRoster"), field("peopleTruncated", "TeamRoster")}
	withPath := field("people", "TeamRoster")
	withPath.Path = ast.Path{ast.PathName("teamRoster"), ast.PathName("people")}
	wrongCode := field("people", "TeamRoster")
	wrongCode.Extensions = map[string]any{"code": "INTERNAL_SERVER_ERROR"}
	env := func(status int, list gqlerror.List) error {
		return &graphql.HTTPError{StatusCode: status, Response: graphql.Response{Errors: list}}
	}
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"all three, HTTP 200", three, true},
		{"one of the three", gqlerror.List{field("peopleTotal", "TeamRoster")}, true},
		{"all three, HTTP 400", env(400, three), true},
		{"all three, HTTP 502", env(502, three), false},
		{"all three, HTTP 504", env(504, three), false},
		{"all three, HTTP 500", env(500, three), false},
		{"with a response path", gqlerror.List{withPath}, false},
		{"another code", gqlerror.List{wrongCode}, false},
		{"mixed with another error", gqlerror.List{field("people", "TeamRoster"), {Message: "boom", Extensions: map[string]any{"code": "INTERNAL_SERVER_ERROR"}}}, false},
		{"the field of another type", gqlerror.List{field("people", "TeamRosterEntry")}, false},
		{"another field of TeamRoster", gqlerror.List{field("somethingElse", "TeamRoster")}, false},
		{"an empty envelope", gqlerror.List{}, false},
		{"a transport failure", errors.New("dial tcp: connection refused"), false},
		{"nil", nil, false},
	} {
		if got := RosterPeopleUnsupported(c.err); got != c.want {
			t.Errorf("%s: RosterPeopleUnsupported = %v, want %v", c.name, got, c.want)
		}
	}
}
