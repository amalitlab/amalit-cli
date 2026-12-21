package api

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// cli#4220 F1 (cli#3944): the gates that make resending a request safe, each pinned to the number of requests it sends.

const dropDoc = `query Q { ticker { name eventTag eventReasons } }`

// scripted answers each request in turn with the error the case gives for it, and records what it was sent.
type scripted struct {
	answers []error
	queries []string
}

func (s *scripted) MakeRequest(_ context.Context, req *graphql.Request, resp *graphql.Response) error {
	s.queries = append(s.queries, req.Query)
	i := len(s.queries) - 1
	if i >= len(s.answers) {
		return nil
	}
	return s.answers[i]
}

func unknown(field, typ string) *gqlerror.Error {
	return &gqlerror.Error{Message: `Cannot query field "` + field + `" on type "` + typ + `".`, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}
}

func run(c graphql.Client) error {
	return c.MakeRequest(context.Background(), &graphql.Request{Query: dropDoc}, &graphql.Response{})
}

// An error that is not, whole, an unknown-field rejection naming a listed field sends ONE request and returns that error.
func TestDropUnknownFieldsSendsExactlyOneRequestUnlessItIsAListedRejection4220(t *testing.T) {
	withPath := unknown("eventTag", "Ticker")
	withPath.Path = ast.Path{ast.PathName("ticker")}
	cases := []struct {
		name string
		err  error
	}{
		{"an error with a path", gqlerror.List{withPath}},
		{"another code", gqlerror.List{{Message: `Cannot query field "eventTag" on type "Ticker".`, Extensions: map[string]any{"code": "INTERNAL_SERVER_ERROR"}}}},
		{"no code", gqlerror.List{{Message: `Cannot query field "eventTag" on type "Ticker".`}}},
		{"an unlisted field only", gqlerror.List{unknown("slug", "Ticker")}},
		{"a listed name on another type", gqlerror.List{unknown("eventTag", "Subscription")}},
		{"mixed: a listed field and a resolver refusal", gqlerror.List{unknown("eventTag", "Ticker"), {Message: "forbidden", Extensions: map[string]any{"code": "FORBIDDEN"}}}},
		{"mixed: a listed field and another pathless validation error", gqlerror.List{unknown("eventTag", "Ticker"), {Message: `Unknown argument "x" on field "Ticker.slug".`, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}}},
		{"a message that is not an unknown-field one", gqlerror.List{{Message: `Unknown argument "x"`, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}}},
		{"a non-200 envelope", &graphql.HTTPError{StatusCode: 502, Response: graphql.Response{Errors: gqlerror.List{unknown("eventTag", "Ticker")}}}},
		{"a transport error", errors.New("connection reset")},
		{"no error", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := &scripted{answers: []error{c.err, nil}}
			err := run(DropUnknownFields(in, "Ticker.eventTag", "Ticker.eventReasons"))
			if len(in.queries) != 1 {
				t.Fatalf("requests = %d, want exactly 1: %q", len(in.queries), in.queries)
			}
			if in.queries[0] != dropDoc {
				t.Errorf("the one request is the document as given: %q", in.queries[0])
			}
			if (err == nil) != (c.err == nil) || err != nil && !errors.Is(err, c.err) && err.Error() != c.err.Error() {
				t.Errorf("the first answer comes back as it is: got %v want %v", err, c.err)
			}
		})
	}
}

// A listed rejection, whole, is resent once, without exactly the names it rejected; the second answer is the result.
func TestDropUnknownFieldsResendsOnceWithoutTheRejectedNames4220(t *testing.T) {
	cases := []struct {
		name    string
		first   gqlerror.List
		wantDoc string
	}{
		{"one field", gqlerror.List{unknown("eventTag", "Ticker")}, `query Q { ticker { name eventReasons } }`},
		{"a listed and an unlisted field: only the listed one is dropped", gqlerror.List{unknown("eventTag", "Ticker"), unknown("slug", "Ticker")}, `query Q { ticker { name eventReasons } }`},
		{"two fields in one envelope", gqlerror.List{unknown("eventTag", "Ticker"), unknown("eventReasons", "Ticker")}, `query Q { ticker { name } }`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := &scripted{answers: []error{c.first, nil}}
			resp := &graphql.Response{Errors: gqlerror.List{{Message: "stale"}}}
			err := DropUnknownFields(in, "Ticker.eventTag", "Ticker.eventReasons").MakeRequest(context.Background(), &graphql.Request{Query: dropDoc}, resp)
			if err != nil {
				t.Fatalf("the resend's answer is the result: %v", err)
			}
			if len(in.queries) != 2 {
				t.Fatalf("requests = %d, want 2: %q", len(in.queries), in.queries)
			}
			if strings.Join(strings.Fields(in.queries[1]), " ") != c.wantDoc {
				t.Errorf("resent document %q, want %q", in.queries[1], c.wantDoc)
			}
			if len(resp.Errors) != 0 {
				t.Errorf("the rejection is cleared before the resend: %v", resp.Errors)
			}
		})
	}
}

// The resend is the only one: a second rejection, even of a listed field, is returned and not resent again.
func TestDropUnknownFieldsResendsOnlyOnce4220(t *testing.T) {
	in := &scripted{answers: []error{gqlerror.List{unknown("eventTag", "Ticker")}, gqlerror.List{unknown("eventReasons", "Ticker")}, nil}}
	err := run(DropUnknownFields(in, "Ticker.eventTag", "Ticker.eventReasons"))
	if err == nil || len(in.queries) != 2 {
		t.Fatalf("one resend, then the error back: requests=%d err=%v", len(in.queries), err)
	}
}

// F3: a long-lived client sends the next requests without the rejected field at once, and asks again after the reprobe.
func TestDropUnknownFieldsRemembersARejection4220(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	in := &scripted{answers: []error{gqlerror.List{unknown("eventTag", "Ticker")}, nil, nil, nil, nil}}
	c := DropUnknownFields(in, "Ticker.eventTag").(*droppingClient)
	c.now = func() time.Time { return now }

	if err := run(c); err != nil || len(in.queries) != 2 {
		t.Fatalf("first call pays the rejection and the resend: requests=%d err=%v", len(in.queries), err)
	}
	if err := run(c); err != nil || len(in.queries) != 3 {
		t.Fatalf("second call sends one request: requests=%d err=%v", len(in.queries), err)
	}
	if strings.Contains(in.queries[2], "eventTag") {
		t.Errorf("without the remembered field: %q", in.queries[2])
	}
	now = now.Add(dropReprobeEvery - time.Second)
	if err := run(c); err != nil || len(in.queries) != 4 || strings.Contains(in.queries[3], "eventTag") {
		t.Fatalf("still remembered just before the reprobe: requests=%d", len(in.queries))
	}
	now = now.Add(2 * time.Second)
	if err := run(c); err != nil || len(in.queries) != 5 || !strings.Contains(in.queries[4], "eventTag") {
		t.Fatalf("asks for the field again after the reprobe, and an upgraded server answers it: requests=%d %q", len(in.queries), in.queries)
	}
}

// F2: withoutField, directly.
func TestWithoutField4220(t *testing.T) {
	cases := []struct{ name, in, field, want string }{
		{"a leaf", `{ a { b c } }`, "b", `{ a {  c } }`},
		{"a field with a block", `{ a { b { x y } c } }`, "b", `{ a {  c } }`},
		{"a field with arguments", `{ a { b(first: 5, after: "x)") c } }`, "b", `{ a {  c } }`},
		{"a field with arguments and a block", `{ a { b(first: 5) { x } c } }`, "b", `{ a {  c } }`},
		{"a field with a directive", `{ a { b @include(if: $v) c } }`, "b", `{ a {  c } }`},
		{"an alias before the name", `{ a { alias: b c } }`, "b", `{ a {  c } }`},
		{"every selection of the name", `{ a { b c } d { e b } }`, "b", `{ a {  c } d { e  } }`},
		{"a comment between the name and its block", "{ a { b # note\n { x } c } }", "b", `{ a {  c } }`},
		{"a longer name is left alone", `{ a { bb abb b_ c } }`, "b", `{ a { bb abb b_ c } }`},
		{"a name in a string is left alone", `{ a(x: "b") { c } }`, "b", `{ a(x: "b") { c } }`},
		{"a name in a comment is left alone", "{ a { # b\n c } }", "b", "{ a { # b\n c } }"},
		{"a name in an argument list is left alone", `{ a(x: {b: 1}) { c } }`, "b", `{ a(x: {b: 1}) { c } }`},
		{"a variable of that name is left alone", `query Q($b: Int) { a(x: $b) { c } }`, "b", `query Q($b: Int) { a(x: $b) { c } }`},
		{"a selection only aliased to the name is left alone", `{ a { b: c d } }`, "b", `{ a { b: c d } }`},
		{"the name absent", `{ a { c } }`, "b", `{ a { c } }`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := withoutField(c.in, c.field); got != c.want {
				t.Errorf("withoutField(%q, %q) = %q, want %q", c.in, c.field, got, c.want)
			}
		})
	}
}

// withoutField cuts every selection of a NAME, with no knowledge of its type, so it is safe only for a document that
// selects each dropped name once. Every document a command wraps is listed here with the names it drops; a document that
// selects one twice (an alarm reason that also names eventType, say) fails here before it strips one silently
// (cli#4220, the BLIND seat's P2).
func TestWrappedDocumentsSelectEachDroppedNameOnce4220(t *testing.T) {
	ticker := []string{"eventReasons", "eventTag", "eventAssigneeRole"}
	cases := []struct {
		op    string
		query string
		names []string
	}{
		{"DueWakes", gen.DueWakes_Operation, []string{"eventType"}},
		{"TeamDueWakes", gen.TeamDueWakes_Operation, []string{"eventType"}},
		{"TeamDueWakesInstructed", gen.TeamDueWakesInstructed_Operation, []string{"eventType"}},
		{"TeamDueWakesPreview", gen.TeamDueWakesPreview_Operation, []string{"eventType"}},
		{"TeamDueWakesPreviewInstructed", gen.TeamDueWakesPreviewInstructed_Operation, []string{"eventType"}},
		{"WorkerWakeSettings", gen.WorkerWakeSettings_Operation, []string{"optOuts"}},
		{"SetWorkerWakeSettings", gen.SetWorkerWakeSettings_Operation, []string{"optOuts"}},
		{"SetWorkerWakeSettingsInstructed", gen.SetWorkerWakeSettingsInstructed_Operation, []string{"optOuts"}},
		{"ListTickers", gen.ListTickers_Operation, ticker},
		{"GetTicker", gen.GetTicker_Operation, ticker},
		{"ListTickersPage", gen.ListTickersPage_Operation, ticker},
		{"CreateTicker", gen.CreateTicker_Operation, ticker},
		{"UpdateTicker", gen.UpdateTicker_Operation, ticker},
		{"UpdateTickerInstructed", gen.UpdateTickerInstructed_Operation, ticker},
		{"ApplyAgentTickerTemplates", gen.ApplyAgentTickerTemplates_Operation, ticker},
		{"ApplyAgentTickerTemplatesInstructed", gen.ApplyAgentTickerTemplatesInstructed_Operation, ticker},
	}
	for _, c := range cases {
		for _, name := range c.names {
			if n := len(regexp.MustCompile(`\b`+name+`\b`).FindAllStringIndex(c.query, -1)); n != 1 {
				t.Errorf("%s selects %s %d times, want once", c.op, name, n)
			}
		}
	}
}
