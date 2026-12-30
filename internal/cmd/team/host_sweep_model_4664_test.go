package team

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gqltypes"
)

// twoErrorOlderServer4664 is the answer of a server that lacks reportHostSessionModel to an operation declaring
// `$input: ReportHostSessionModelInput!`: graphql 16.13.1 validate against a schema without the field returns the
// unknown input type AND the unknown field, in this order, both without a path (cli#4664). The single-error stub of
// cli#4634 never had the first error.
const twoErrorOlderServer4664 = `{"errors":[` +
	`{"message":"Unknown type \"ReportHostSessionModelInput\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},` +
	`{"message":"Cannot query field \"reportHostSessionModel\" on type \"Mutation\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`

// The real older-server answer is recognised through the real client, and the pass stops at the first refusal instead
// of logging a failure per session. Red on main: the helper required every error to be the field error, so the pass
// went on to the second session and logged "model report failed" for each.
func TestModelSweepStopsOnTheTwoErrorOlderServer4664(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(twoErrorOlderServer4664))
	}))
	t.Cleanup(srv.Close)
	c, err := api.NewClient(srv.URL, "key", srv.Client())
	if err != nil {
		t.Fatal(err)
	}

	f := oneSession("v1")
	f.sessions = append(f.sessions, modelSweepSession{SessionID: "s2"})
	f.files["s2"], f.models["/t/s2.jsonl"] = "/t/s2.jsonl", "claude-opus-5-5"
	d := f.deps()
	d.report = func(ctx context.Context, in gqltypes.ReportHostSessionModelInput) (bool, error) {
		f.reports = append(f.reports, in)
		_, err := gen.ReportHostSessionModel(ctx, c, &in)
		return false, err
	}
	runModelSweep(context.Background(), d)
	if len(f.reports) != 1 {
		t.Errorf("the pass stops once at the older server's refusal, got %d reports", len(f.reports))
	}
	for _, l := range f.logs {
		t.Errorf("an older server is skipped without noise, got log %q", l)
	}
}
