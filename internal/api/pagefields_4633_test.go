package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

type fn4633 func(context.Context, *graphql.Request, *graphql.Response) error

func (f fn4633) MakeRequest(ctx context.Context, q *graphql.Request, r *graphql.Response) error {
	return f(ctx, q, r)
}

func validation4633(path ...ast.PathElement) error {
	return gqlerror.List{&gqlerror.Error{Message: "Cannot query field", Path: ast.Path(path), Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}}
}

// An older server refuses the whole probe document at validation; a current
// one answers it. Only the first is "unsupported"; any other failure is an
// error, never a silent downgrade (cli#4633).
func TestPageFieldsSupported4633(t *testing.T) {
	ok := func(_ context.Context, _ *graphql.Request, r *graphql.Response) error {
		return json.Unmarshal([]byte(`{"node":null,"commentThreads":{"items":[]}}`), r.Data)
	}
	cases := []struct {
		name    string
		err     error
		want    bool
		wantErr bool
	}{
		{"supported", nil, true, false},
		{"validation refusal, no path: unsupported", validation4633(), false, false},
		{"validation error with a path is an execution error", validation4633(ast.PathName("node")), false, true},
		// QA F1 (cli#4633): a server that HAS the fields runs the probe, and its commentThreads answers an execution
		// error at a path for the placeholder ref. That is "supported", not a failure.
		{"execution error at a path: the document ran, so supported", gqlerror.List{&gqlerror.Error{Message: "no such target", Path: ast.Path{ast.PathName("commentThreads")}, Extensions: map[string]any{"code": "COMMENT_TARGET_NOT_FOUND"}}}, true, false},
		// An older server may refuse with HTTP 400 and the GraphQL body (blind F4): unwrapped from the HTTPError.
		{"validation body inside an HTTP 400: unsupported", &graphql.HTTPError{StatusCode: 400, Response: graphql.Response{Errors: gqlerror.List{&gqlerror.Error{Message: "Cannot query field", Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}}}}, false, false},
		{"other code is an error", gqlerror.List{&gqlerror.Error{Message: "boom", Extensions: map[string]any{"code": "INTERNAL_SERVER_ERROR"}}}, false, true},
		{"transport error", errors.New("connection refused"), false, true},
		// A message that merely says "page" must not decide: only the code and the path do.
		{"validation refusal about another field is still the probe's own refusal", gqlerror.List{&gqlerror.Error{Message: "something else entirely", Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := fn4633(func(ctx context.Context, q *graphql.Request, r *graphql.Response) error {
				if tc.err != nil {
					return tc.err
				}
				return ok(ctx, q, r)
			})
			got, err := PageFieldsSupported(context.Background(), c)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}

func TestPageFieldsSupportedProbesOncePerClient4633(t *testing.T) {
	calls := 0
	c := &countingClient4633{fn: func(_ context.Context, _ *graphql.Request, r *graphql.Response) error {
		calls++
		return json.Unmarshal([]byte(`{"node":null,"commentThreads":{"items":[]}}`), r.Data)
	}}
	for i := 0; i < 3; i++ {
		if ok, err := PageFieldsSupported(context.Background(), c); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	if calls != 1 {
		t.Fatalf("probe ran %d times", calls)
	}
}

type countingClient4633 struct {
	fn func(context.Context, *graphql.Request, *graphql.Response) error
}

func (c *countingClient4633) MakeRequest(ctx context.Context, q *graphql.Request, r *graphql.Response) error {
	return c.fn(ctx, q, r)
}

func TestReadAllPages4633(t *testing.T) {
	// 450 rows, pages of 200: three reads, every row, in order.
	rows := make([]int, 450)
	for i := range rows {
		rows[i] = i
	}
	var offsets []int
	got, err := ReadAllPages(context.Background(), "edges", func(offset int) ([]int, bool, error) {
		offsets = append(offsets, offset)
		end := offset + PageSize
		if end > len(rows) {
			end = len(rows)
		}
		return rows[offset:end], end < len(rows), nil
	})
	if err != nil || len(got) != 450 || got[449] != 449 || len(offsets) != 3 || offsets[2] != 400 {
		t.Fatal(err, len(got), offsets)
	}
}

func TestReadAllPagesCapIsLoud4633(t *testing.T) {
	_, err := ReadAllPages(context.Background(), "edges", func(offset int) ([]int, bool, error) {
		return []int{offset}, true, nil
	})
	if err == nil || !strings.Contains(err.Error(), "edges") || !strings.Contains(err.Error(), "pages") {
		t.Fatalf("cap not reported: %v", err)
	}
}

func TestReadAllPagesNoProgressIsAnError4633(t *testing.T) {
	_, err := ReadAllPages(context.Background(), "replies", func(int) ([]int, bool, error) { return nil, true, nil })
	if err == nil {
		t.Fatal("an empty page that claims more must not loop")
	}
}

func TestReadAllPagesPropagatesFetchError4633(t *testing.T) {
	boom := errors.New("boom")
	_, err := ReadAllPages(context.Background(), "edges", func(int) ([]int, bool, error) { return nil, false, boom })
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
}
