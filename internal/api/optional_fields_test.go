package api

import (
	"context"
	"errors"
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"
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

// withoutField cuts every selection of a NAME, with no knowledge of its type, so it is safe only for a document in which
// every selection of a dropped name is one the call lists as Type.field: a document that also selects the name on another
// type (an alarm reason that also names eventType, say) would be stripped there silently (cli#4220). Neither side is
// hand-kept (cli#4259): the Type.field entries of each wrapper come from its DropUnknownFields call in the command
// packages, and its wrapped documents are the generated operations that select one of them, found by walking each
// document against the schema snapshot. A new wrapped operation, or a new dropped name, is therefore checked without
// anyone remembering to list it.
func TestWrappedDocumentsSelectOnlyTheListedTypesOfADroppedName4220(t *testing.T) {
	calls := dropCallsInSource4259(t)
	if len(calls) == 0 {
		t.Fatal("found no DropUnknownFields call: the derivation reads nothing")
	}
	schema := snapshotSchema4259(t)
	ops := generatedOperations(t)
	for _, call := range calls {
		wrapped := 0
		for op, query := range ops {
			listed, others, err := droppedSelections(schema, query, call.entries)
			if err != nil {
				t.Fatalf("%s: %v", op, err)
			}
			if len(listed) == 0 {
				continue
			}
			wrapped++
			for _, other := range others {
				t.Errorf("%s (wrapped by %s) also selects %s, which withoutField would strip with the listed selections of that name", op, call.at, other)
			}
		}
		if wrapped == 0 {
			t.Errorf("%s: no generated operation selects any of %v: the call wraps nothing", call.at, call.entries)
		}
	}
}

// The check sees the hazard it exists for, and not a selection it should leave alone: on synthetic documents, so it cannot
// go quiet (cli#4259).
func TestDroppedSelectionCheckSeesAnUnlistedSelection4259(t *testing.T) {
	schema, gerr := gqlparser.LoadSchema(&ast.Source{Name: "synthetic", Input: `
type Query { reason: Reason  other: Other }
type Reason { eventType: String  name: String }
type Other { eventType: String  name: String }
`})
	if gerr != nil {
		t.Fatal(gerr)
	}
	entries := []string{"Reason.eventType"}
	cases := []struct {
		name, doc string
		listed    int
		others    int
	}{
		{"the listed type only", `query { reason { eventType name } }`, 1, 0},
		{"the listed type and another with the same name", `query { reason { eventType } other { eventType } }`, 1, 1},
		{"another type only: not a wrapped document", `query { other { eventType } }`, 0, 1},
		{"a fragment on the other type", `query { reason { eventType } other { ...O } } fragment O on Other { eventType }`, 1, 1},
		{"no dropped name", `query { reason { name } }`, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			listed, others, err := droppedSelections(schema, c.doc, entries)
			if err != nil {
				t.Fatal(err)
			}
			if len(listed) != c.listed || len(others) != c.others {
				t.Errorf("listed %v, others %v; want %d and %d", listed, others, c.listed, c.others)
			}
		})
	}
}

func snapshotSchema4259(t *testing.T) *ast.Schema {
	t.Helper()
	sdl, err := os.ReadFile(filepath.Join("..", "..", "schema", "schema.graphql"))
	if err != nil {
		t.Fatalf("read schema snapshot: %v", err)
	}
	schema, gerr := gqlparser.LoadSchema(&ast.Source{Name: "schema.graphql", Input: string(sdl)})
	if gerr != nil {
		t.Fatalf("parse schema snapshot: %v", gerr)
	}
	return schema
}

// droppedSelections walks a document against the schema and returns the selections of the call's Type.field entries
// (listed), and the selections of a dropped NAME on a type the call does not list (others), as "Type.field".
func droppedSelections(schema *ast.Schema, query string, entries []string) (listed, others []string, err error) {
	names := map[string]bool{}
	for _, e := range entries {
		_, name, _ := strings.Cut(e, ".")
		names[name] = true
	}
	doc, perr := parser.ParseQuery(&ast.Source{Name: "doc", Input: query})
	if perr != nil {
		return nil, nil, perr
	}
	if errs := validator.Validate(schema, doc); len(errs) > 0 {
		return nil, nil, errs
	}
	var visit func(set ast.SelectionSet)
	visit = func(set ast.SelectionSet) {
		for _, sel := range set {
			switch s := sel.(type) {
			case *ast.Field:
				if names[s.Name] && s.ObjectDefinition != nil {
					entry := s.ObjectDefinition.Name + "." + s.Name
					if slices.Contains(entries, entry) {
						listed = append(listed, entry)
					} else {
						others = append(others, entry)
					}
				}
				visit(s.SelectionSet)
			case *ast.InlineFragment:
				visit(s.SelectionSet)
			}
		}
	}
	for _, op := range doc.Operations {
		visit(op.SelectionSet)
	}
	for _, frag := range doc.Fragments {
		visit(frag.SelectionSet)
	}
	return listed, others, nil
}

// dropCall is one DropUnknownFields call in the source: where it is, and the Type.field entries it drops.
type dropCall struct {
	at      string
	entries []string
}

// dropCallsInSource4259 reads every non-test Go file under internal/ and returns each DropUnknownFields call.
func dropCallsInSource4259(t *testing.T) []dropCall {
	t.Helper()
	var out []dropCall
	fset := token.NewFileSet()
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, string(filepath.Separator)+"gen"+string(filepath.Separator)) {
			return nil
		}
		f, err := goparser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		goast.Inspect(f, func(n goast.Node) bool {
			call, ok := n.(*goast.CallExpr)
			if !ok {
				return true
			}
			fn := ""
			switch f := call.Fun.(type) {
			case *goast.SelectorExpr:
				fn = f.Sel.Name
			case *goast.Ident:
				fn = f.Name
			}
			if fn != "DropUnknownFields" {
				return true
			}
			dc := dropCall{at: fset.Position(call.Pos()).String()}
			for _, arg := range call.Args[1:] {
				lit, ok := arg.(*goast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Errorf("%s: a DropUnknownFields name that is not a string literal cannot be derived", fset.Position(arg.Pos()))
					continue
				}
				v, _ := strconv.Unquote(lit.Value)
				if _, _, ok := strings.Cut(v, "."); !ok {
					t.Errorf("%s: %q is not Type.field", fset.Position(arg.Pos()), v)
					continue
				}
				dc.entries = append(dc.entries, v)
			}
			out = append(out, dc)
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// generatedOperations returns every "<Name>_Operation" document of the generated client, by operation name.
func generatedOperations(t *testing.T) map[string]string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, filepath.Join("gen", "generated.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, decl := range f.Decls {
		gd, ok := decl.(*goast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*goast.ValueSpec)
			for i, id := range vs.Names {
				if !strings.HasSuffix(id.Name, "_Operation") || i >= len(vs.Values) {
					continue
				}
				if lit, ok := vs.Values[i].(*goast.BasicLit); ok && lit.Kind == token.STRING {
					v, _ := strconv.Unquote(lit.Value)
					out[strings.TrimSuffix(id.Name, "_Operation")] = v
				}
			}
		}
	}
	if len(out) < 100 {
		t.Fatalf("read only %d generated operations: the derivation reads too little", len(out))
	}
	return out
}
