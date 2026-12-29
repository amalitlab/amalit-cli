package lists_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/lists"
)

// stub is a GraphQL server for one list: pageOps answer the page field from `total` rows, a server that predates
// amalit-server#9357 (older) refuses the page document with the validation rejection, and oldOps answer the old field.
type stub struct {
	mu    sync.Mutex
	older bool
	total int
	ops   []string
	vars  []map[string]any
}

func (s *stub) client(t *testing.T) graphql.Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		s.ops = append(s.ops, body.OperationName)
		s.vars = append(s.vars, body.Variables)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(body.OperationName, "Page") {
			if s.older {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprint(w, `{"errors":[{"message":"Cannot query field \"hostSweepRunsPage\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`)
				return
			}
			limit, offset := int(body.Variables["limit"].(float64)), int(body.Variables["offset"].(float64))
			end := offset + limit
			if end > s.total {
				end = s.total
			}
			var items []string
			for i := offset; i < end; i++ {
				items = append(items, row(i))
			}
			_, _ = fmt.Fprintf(w, `{"data":{"hostSweepRunsPage":{"hasMore":%t,"total":%d,"items":[%s]}}}`, end < s.total, s.total, strings.Join(items, ","))
			return
		}
		// The old field serves its own cut: at most 100 (the old hostSweepRuns refuses more).
		limit := 20
		if v, ok := body.Variables["limit"].(float64); ok {
			limit = int(v)
		}
		if limit > 100 {
			_, _ = fmt.Fprint(w, `{"errors":[{"message":"limit must be 1 to 100","extensions":{"code":"BAD_USER_INPUT"}}]}`)
			return
		}
		var items []string
		for i := 0; i < limit && i < s.total; i++ {
			items = append(items, row(i))
		}
		_, _ = fmt.Fprintf(w, `{"data":{"hostSweepRuns":[%s]}}`, strings.Join(items, ","))
	}))
	t.Cleanup(srv.Close)
	c, err := api.NewClient(srv.URL, "key", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func row(i int) string {
	return fmt.Sprintf(`{"id":"r%d","hostId":"h1","runId":"run-%d","startedAt":"2026-01-01T00:00:00Z","endedAt":"2026-01-01T00:00:01Z","mode":"APPLY","planned":1,"applied":1,"skipped":0,"failed":0,"recordedAt":"2026-01-01T00:00:02Z","lines":[{"worker":"w","outcome":"APPLIED","reason":"ok"}]}`, i, i)
}

// A list longer than the old cut returns every row through the loop, in order, and asking for more than 100 runs
// through the page is not refused (the old hostSweepRuns refuses outside 1..100). A mutant that drops the loop returns
// 200 rows here and fails.
func TestHostSweepRunsReadsEveryRowThroughThePages4632(t *testing.T) {
	s := &stub{total: 450}
	limit := 450
	got, err := lists.HostSweepRuns(context.Background(), s.client(t), "app", "h1", &limit)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.HostSweepRuns) != 450 || got.HostSweepRuns[0].Id != "r0" || got.HostSweepRuns[449].Id != "r449" {
		t.Fatalf("got %d rows", len(got.HostSweepRuns))
	}
	if len(got.HostSweepRuns[0].Lines) != 1 || got.HostSweepRuns[0].Lines[0].Reason != "ok" {
		t.Errorf("a row must keep its nested lines: %+v", got.HostSweepRuns[0])
	}
	if strings.Join(s.ops, ",") != "HostSweepRunsPage,HostSweepRunsPage,HostSweepRunsPage" {
		t.Errorf("ops %v: pages only, no call of the old field", s.ops)
	}
}

// A caller's own limit is honoured exactly: 130 rows are two pages' worth only if asked for.
func TestHostSweepRunsHonoursTheCallersLimit4632(t *testing.T) {
	s := &stub{total: 450}
	limit := 130
	got, err := lists.HostSweepRuns(context.Background(), s.client(t), "app", "h1", &limit)
	if err != nil || len(got.HostSweepRuns) != 130 {
		t.Fatalf("%d rows, %v", len(got.HostSweepRuns), err)
	}
	if len(s.ops) != 1 || s.vars[0]["limit"].(float64) != 130 {
		t.Errorf("one page of exactly the limit, got %v %v", s.ops, s.vars)
	}
}

// A server that predates the page fields (the validation rejection naming the page field) is read through the old
// field, and still lists. Decided by the parsed rejection, never by its message text.
func TestListsFallBackToTheOldFieldOnAnOlderServer4632(t *testing.T) {
	s := &stub{older: true, total: 450}
	limit := 50
	got, err := lists.HostSweepRuns(context.Background(), s.client(t), "app", "h1", &limit)
	if err != nil || len(got.HostSweepRuns) != 50 {
		t.Fatalf("%d rows, %v", len(got.HostSweepRuns), err)
	}
	if strings.Join(s.ops, ",") != "HostSweepRunsPage,HostSweepRuns" {
		t.Errorf("ops %v, want the page attempt then the old field", s.ops)
	}
}

// Only that rejection falls back: any other failure of the first page is the caller's, not a reason to read another
// field (a hidden retry could turn a refusal into a list read under other rules).
func TestAnotherFailureOfThePageDoesNotFallBack4632(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"errors":[{"message":"Cannot query field \"hostSweepRunsPage\" on type \"Query\". (a note from the host, not the server)","extensions":{"code":"FORBIDDEN"}}]}`)
	}))
	defer srv.Close()
	c, _ := api.NewClient(srv.URL, "key", srv.Client())
	if _, err := lists.HostSweepRuns(context.Background(), c, "app", "h1", nil); err == nil {
		t.Fatal("a FORBIDDEN answer that merely mentions the field must not read as an older server")
	}
}
