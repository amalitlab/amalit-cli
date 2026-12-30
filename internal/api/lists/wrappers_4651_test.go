package lists_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/lists"
)

type wrapper4651 struct {
	name  string // the wrapper, and the page operation is name + "Page"
	op    string // the page operation's name
	field string // the page field it reads
	call  func(ctx context.Context, c graphql.Client) (any, error)
	// emptyOnNil: the page field is nullable (agentTaskTreePage), so no page is an empty list; every other field is not
	// nullable, and no page is a malformed answer.
	emptyOnNil bool
}

func wrappers4651() []wrapper4651 {
	big := 450
	return []wrapper4651{
		{"AgentTeamHosts", "AgentTeamHostsPage", "agentTeamHostsPage", func(ctx context.Context, c graphql.Client) (any, error) { return lists.AgentTeamHosts(ctx, c, "a") }, false},
		{"AgentTaskTree", "AgentTaskTreePage", "agentTaskTreePage", func(ctx context.Context, c graphql.Client) (any, error) { return lists.AgentTaskTree(ctx, c, "r") }, true},
		{"AgentTaskIndexList", "AgentTaskIndexListPage", "agentTaskListPage", func(ctx context.Context, c graphql.Client) (any, error) { return lists.AgentTaskIndexList(ctx, c, "r") }, false},
		{"AgentProcessIndexList", "AgentProcessIndexListPage", "agentProcessListPage", func(ctx context.Context, c graphql.Client) (any, error) {
			return lists.AgentProcessIndexList(ctx, c, "r")
		}, false},
		{"RouterRegister", "RouterRegisterPage", "attendeeRegisterPage", func(ctx context.Context, c graphql.Client) (any, error) {
			return lists.RouterRegister(ctx, c, "w", "a")
		}, false},
		{"TeamAttendeeRegister", "TeamAttendeeRegisterPage", "attendeeRegisterPage", func(ctx context.Context, c graphql.Client) (any, error) {
			return lists.TeamAttendeeRegister(ctx, c, "a", nil, nil)
		}, false},
		{"EffectiveModelGroups", "EffectiveModelGroupsPage", "effectiveModelGroupsPage", func(ctx context.Context, c graphql.Client) (any, error) {
			return lists.EffectiveModelGroups(ctx, c, "a")
		}, false},
		{"AgentModelGroups", "AgentModelGroupsPage", "agentModelGroupsPage", func(ctx context.Context, c graphql.Client) (any, error) { return lists.AgentModelGroups(ctx, c, "a") }, false},
		{"AgentTickerSubscriptions", "AgentTickerSubscriptionsPage", "agentTickerSubscriptionsPage", func(ctx context.Context, c graphql.Client) (any, error) {
			return lists.AgentTickerSubscriptions(ctx, c, "a")
		}, false},
		{"QuestionLogs", "QuestionLogsPage", "questionLogsPage", func(ctx context.Context, c graphql.Client) (any, error) { return lists.QuestionLogs(ctx, c, nil, nil) }, false},
		{"MemoryUsageSummary", "MemoryUsageSummaryPage", "memoryUsageSummaryPage", func(ctx context.Context, c graphql.Client) (any, error) { return lists.MemoryUsageSummary(ctx, c, "m") }, false},
		{"SecretChangeRequests", "SecretChangeRequestsPage", "secretChangeRequestsPage", func(ctx context.Context, c graphql.Client) (any, error) { return lists.SecretChangeRequests(ctx, c) }, false},
		{"MyPasskeys", "MyPasskeysPage", "myPasskeysPage", func(ctx context.Context, c graphql.Client) (any, error) { return lists.MyPasskeys(ctx, c) }, false},
		{"ChatAiConfigChoices", "ChatAiConfigChoicesPage", "chatAiConfigChoicesPage", func(ctx context.Context, c graphql.Client) (any, error) {
			return lists.ChatAiConfigChoices(ctx, c, "a")
		}, false},
		{"HostSweepRuns", "HostSweepRunsPage", "hostSweepRunsPage", func(ctx context.Context, c graphql.Client) (any, error) {
			return lists.HostSweepRuns(ctx, c, "a", "h", &big)
		}, false},
		{"MyHostLaunchConsents", "MyHostLaunchConsentsPage", "myHostLaunchConsentsPage", func(ctx context.Context, c graphql.Client) (any, error) {
			return lists.MyHostLaunchConsents(ctx, c, &big)
		}, false},
	}
}

// rowCount4651 counts the rows of a wrapper's answer: every answer type is one struct holding one slice.
func rowCount4651(t *testing.T, resp any) int {
	t.Helper()
	v := reflect.ValueOf(resp)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		t.Fatalf("answer %T is not a non-nil pointer", resp)
	}
	v = v.Elem()
	if v.NumField() != 1 || v.Field(0).Kind() != reflect.Slice {
		t.Fatalf("answer %T is not one slice", resp)
	}
	return v.Field(0).Len()
}

// server4651 answers page operations from `total` empty rows (the shape of a row is not under test), an optional nil
// page, or the older-server rejection; any other operation is the old field, answered empty. ops records the order.
type server4651 struct {
	mu    sync.Mutex
	ops   []string
	vars  []map[string]any
	total int
	mode  string // "", "nil", "older"
}

func (s *server4651) client(t *testing.T, field string) graphql.Client {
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
		if !strings.HasSuffix(body.OperationName, "Page") {
			_, _ = fmt.Fprint(w, `{"data":{}}`)
			return
		}
		switch s.mode {
		case "older":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"errors":[{"message":"Cannot query field \"%s\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`, field)
		case "nil":
			_, _ = fmt.Fprintf(w, `{"data":{"%s":null}}`, field)
		default:
			limit, offset := int(body.Variables["limit"].(float64)), int(body.Variables["offset"].(float64))
			end := min(offset+limit, s.total)
			items := make([]string, 0, limit)
			for i := offset; i < end; i++ {
				items = append(items, `{}`)
			}
			_, _ = fmt.Fprintf(w, `{"data":{"%s":{"hasMore":%t,"total":%d,"items":[%s]}}}`, field, end < s.total, s.total, strings.Join(items, ","))
		}
	}))
	t.Cleanup(srv.Close)
	c, err := api.NewClient(srv.URL, "key", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Every one of the 16 wrappers reads its whole list through its page field: 450 rows are three pages of at most 200,
// the old field is never touched, and none of them stops after the first page (a mutant that does is red for each).
func TestEveryWrapperReadsEveryRowThroughItsPages4651(t *testing.T) {
	for _, w := range wrappers4651() {
		t.Run(w.name, func(t *testing.T) {
			s := &server4651{total: 450}
			resp, err := w.call(context.Background(), s.client(t, w.field))
			if err != nil {
				t.Fatal(err)
			}
			if n := rowCount4651(t, resp); n != 450 {
				t.Fatalf("%d rows, want 450", n)
			}
			if got, want := strings.Join(s.ops, ","), strings.Repeat(w.op+",", 3); got+"," != want {
				t.Errorf("ops %s, want three %s", got, w.op)
			}
			for i, v := range s.vars {
				if v["limit"].(float64) > 200 || v["offset"].(float64) != float64(i*200) && w.name != "HostSweepRuns" && w.name != "MyHostLaunchConsents" {
					t.Errorf("page %d asked %v", i, v)
				}
			}
		})
	}
}

// A page field answered with null is a malformed answer for every list whose field is not nullable (an empty list
// shown for it would pass for a real one); the one nullable field, agentTaskTreePage, is an empty tree (cli#4651).
func TestAMissingPageIsMalformedUnlessTheFieldIsNullable4651(t *testing.T) {
	for _, w := range wrappers4651() {
		t.Run(w.name, func(t *testing.T) {
			s := &server4651{mode: "nil"}
			resp, err := w.call(context.Background(), s.client(t, w.field))
			if w.emptyOnNil {
				if err != nil || rowCount4651(t, resp) != 0 {
					t.Fatalf("a nil %s is an empty list: %v", w.field, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("a nil %s answered %v, want an error", w.field, resp)
			}
			if !strings.Contains(err.Error(), w.field) || !strings.Contains(err.Error(), "malformed") {
				t.Errorf("message %q should name the field and say malformed", err)
			}
		})
	}
}

// An older server (no page field) is read through the old operation by every wrapper, after exactly one page attempt.
func TestEveryWrapperFallsBackOnAnOlderServer4651(t *testing.T) {
	for _, w := range wrappers4651() {
		t.Run(w.name, func(t *testing.T) {
			s := &server4651{mode: "older"}
			if _, err := w.call(context.Background(), s.client(t, w.field)); err != nil {
				t.Fatal(err)
			}
			if len(s.ops) != 2 || s.ops[0] != w.op || strings.HasSuffix(s.ops[1], "Page") {
				t.Errorf("ops %v, want the page attempt then the old operation", s.ops)
			}
		})
	}
}
