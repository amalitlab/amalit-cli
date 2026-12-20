package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// fallbackClient3926 answers the first request with a nameWarning validation refusal and the retry with data.
type fallbackClient3926 struct{ queries []string }

func (c *fallbackClient3926) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	c.queries = append(c.queries, req.Query)
	if strings.Contains(req.Query, "nameWarning") {
		resp.Errors = gqlerror.List{{Message: `Cannot query field "nameWarning" on type "CastWorkerPreview".`, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}}
		return resp.Errors
	}
	if err := json.Unmarshal([]byte(`{"x":1}`), resp.Data); err != nil {
		return err
	}
	resp.Extensions = map[string]any{"ok": true}
	return nil
}

// After a successful retry the refused answer's errors are gone and the retry's extensions are carried.
func TestNameWarningFallbackCarriesTheRetryAnswer3926(t *testing.T) {
	inner := &fallbackClient3926{}
	var data struct{ X int }
	resp := &graphql.Response{Data: &data}
	req := &graphql.Request{Query: "query {\n\t\tagentName" + nameWarningSelection + "\n}"}
	if err := WithNameWarningFallback(inner).MakeRequest(context.Background(), req, resp); err != nil {
		t.Fatal(err)
	}
	if len(inner.queries) != 2 || data.X != 1 || len(resp.Errors) != 0 || resp.Extensions["ok"] != true {
		t.Errorf("queries %d data %+v errors %v ext %v", len(inner.queries), data, resp.Errors, resp.Extensions)
	}
}

// A response whose Data is nil or not a pointer is not a document the fallback can retry into: the refusal stands, no panic.
func TestNameWarningFallbackWithoutADataPointer3926(t *testing.T) {
	for name, data := range map[string]any{"nil": nil, "value": struct{ X int }{}} {
		inner := &fallbackClient3926{}
		req := &graphql.Request{Query: "query {\n\t\tagentName" + nameWarningSelection + "\n}"}
		err := WithNameWarningFallback(inner).MakeRequest(context.Background(), req, &graphql.Response{Data: data})
		if err == nil || len(inner.queries) != 1 {
			t.Errorf("%s: err %v, %d requests, want the refusal after 1", name, err, len(inner.queries))
		}
	}
}
