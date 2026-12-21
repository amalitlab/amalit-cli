package orca

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
)

// cli#4220 (BLIND delta P2): the Subscriptions read wraps its ListTickers document so a server without the ticker event
// fields still answers it. An older server rejects the document at validation; the read must send one rejected request
// and one resend without the fields, and still return the subscriptions.
func TestSubscriptionsAgainstAnOlderServer4220(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OperationName string `json:"operationName"`
			Query         string `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		switch body.OperationName {
		case "ListTickers":
			mu.Lock()
			queries = append(queries, body.Query)
			mu.Unlock()
			var errs []string
			for _, f := range []string{"eventReasons", "eventTag", "eventAssigneeRole"} {
				if strings.Contains(body.Query, f) {
					errs = append(errs, `{"message":"Cannot query field \"`+f+`\" on type \"Ticker\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`)
				}
			}
			if len(errs) > 0 {
				_, _ = w.Write([]byte(`{"errors":[` + strings.Join(errs, ",") + `]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"tickers":[{"id":"tk5","name":"tk5","slug":"tk5","cadenceSeconds":300,"enabled":true,"channels":[],"relevance":"ALWAYS","reasons":[]}]}}`))
		case "TickerSubscribers":
			_, _ = w.Write([]byte(`{"data":{"ticker":{"subscribers":{"items":[{"id":"s1","worker":{"id":"w_j","name":"Joshua","urn":"u"},"viaGrant":false,"createdAt":"2026-10-01T00:00:00Z","endedAt":null}],"hasNextPage":false,"endCursor":null}}}}`))
		default:
			t.Errorf("unexpected operation %q", body.OperationName)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := api.NewClient(srv.URL, "hdr_user_test", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	got, err := graphReads{client: c, app: "app1"}.Subscriptions(context.Background())
	if err != nil {
		t.Fatalf("an older server must still answer the read: %v", err)
	}
	if len(got["w_j"]) != 1 || got["w_j"][0].Interval != 5*time.Minute {
		t.Fatalf("got %+v", got)
	}
	if len(queries) != 2 {
		t.Fatalf("ListTickers sent %d times, want a rejected request and one resend", len(queries))
	}
	for _, f := range []string{"eventReasons", "eventTag", "eventAssigneeRole"} {
		if !strings.Contains(queries[0], f) || strings.Contains(queries[1], f) {
			t.Errorf("%s: first request selects it, the resend must not (first=%v resend=%v)", f, strings.Contains(queries[0], f), strings.Contains(queries[1], f))
		}
	}
}
