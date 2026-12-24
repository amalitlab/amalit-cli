package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4119: `amalit team grant app-worker-list`, the read of an App's pre-fold
// AppGrant rows (appWorkerGrants, hadron-server#7219/#7257). Its three binding
// conditions (Xenophon's CHECKED): (1) an empty page never reads as "this App has
// no grants"; (2) rows are never shown as signed Grants nor as active or allowing;
// (3) the command is transitional: a server without appWorkerGrants is handled
// without a trace, the refusal names hadron-server#6159 and the help says the read goes away
// with the App grant record (help may carry no new issue numbers, cli#2525).

func appGrantRow4119(id, name, revoked string) string {
	r := "null"
	if revoked != "" {
		r = `"` + revoked + `"`
	}
	return `{"id":"` + id + `","name":"` + name + `","grantedAt":"2026-12-01T00:00:00Z","revokedAt":` + r + `,"app":{"id":"capp1"},"worker":{"id":"wkr-` + id + `"},"futureServerField":"must not leak"}`
}

type workerGrantsServer4119 struct {
	mu    sync.Mutex
	pages []map[string]any // each request's variables, in order
	rows  []string         // every row the fake holds, newest first
	total int
	raw   string // when set, the whole response body
}

func (s *workerGrantsServer4119) serve(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.pages = append(s.pages, body.Variables)
		w.Header().Set("Content-Type", "application/json")
		if s.raw != "" {
			_, _ = w.Write([]byte(s.raw))
			return
		}
		off, limit := 0, 20
		if v, ok := body.Variables["offset"].(float64); ok {
			off = int(v)
		}
		if v, ok := body.Variables["limit"].(float64); ok {
			limit = int(v)
		}
		end := off + limit
		if off > len(s.rows) {
			off = len(s.rows)
		}
		if end > len(s.rows) {
			end = len(s.rows)
		}
		total := s.total
		if total == 0 {
			total = len(s.rows)
		}
		_, _ = w.Write([]byte(`{"data":{"appWorkerGrants":{"total":` + itoa4119(total) + `,"items":[` + strings.Join(s.rows[off:end], ",") + `]}}}`))
	}))
}

func itoa4119(n int) string { b, _ := json.Marshal(n); return string(b) }

func runWorkerGrants4119(t *testing.T, s *workerGrantsServer4119, argv ...string) (out, errOut string, err error) {
	t.Helper()
	srv := s.serve(t)
	t.Cleanup(srv.Close)
	f, o := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, argv...))
	err = root.Execute()
	return o.String(), f.IOStreams.ErrOut.(*strings.Builder).String(), err
}

func TestAppWorkerListJSONShapeAndRequest4119(t *testing.T) {
	s := &workerGrantsServer4119{rows: []string{appGrantRow4119("g1", "WORKERS_STAFF", ""), appGrantRow4119("g2", "TICKER_SUBSCRIBE_WORKERS", "2026-12-05T00:00:00Z")}}
	out, _, err := runWorkerGrants4119(t, s, "team", "grant", "app-worker-list", "acme.com:eng", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if e := json.Unmarshal([]byte(out), &got); e != nil {
		t.Fatalf("%v: %s", e, out)
	}
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("page %s", out)
	}
	want := []string{"appId", "grantedAt", "id", "name", "revokedAt", "workerId"}
	var keys []string
	for k := range got.Items[0] {
		keys = append(keys, k)
	}
	if len(keys) != len(want) {
		t.Fatalf("keys %v, want %v (no state, active or allows: only revokedAt tells live from revoked)", keys, want)
	}
	for _, k := range want {
		if _, ok := got.Items[0][k]; !ok {
			t.Errorf("missing key %q in %v", k, got.Items[0])
		}
	}
	if got.Items[0]["revokedAt"] != nil || got.Items[1]["revokedAt"] != "2026-12-05T00:00:00Z" {
		t.Errorf("revokedAt must be null for a live row and the stamp for a revoked one: %v", got.Items)
	}
	if strings.Contains(out, "must not leak") {
		t.Errorf("an unselected server field leaked: %s", out)
	}
	// No filter was named: none may be sent, not even as null (omitted reads as "all").
	v := s.pages[0]
	if _, ok := v["name"]; ok {
		t.Errorf("name sent without --name: %v", v)
	}
	if _, ok := v["state"]; ok {
		t.Errorf("state sent without --state: %v", v)
	}
}

func TestAppWorkerListPagesToTheEndByDefault4119(t *testing.T) {
	var rows []string
	for i := 0; i < 450; i++ {
		rows = append(rows, appGrantRow4119("g"+itoa4119(i), "APP_MEMBERS", ""))
	}
	s := &workerGrantsServer4119{rows: rows}
	out, _, err := runWorkerGrants4119(t, s, "team", "grant", "app-worker-list", "acme.com:eng", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	_ = json.Unmarshal([]byte(out), &got)
	if len(got.Items) != 450 || got.Total != 450 {
		t.Fatalf("one page is not the whole list: got %d items of %d (calls %d)", len(got.Items), got.Total, len(s.pages))
	}
	if len(s.pages) < 3 {
		t.Fatalf("450 rows at 200 a page need at least 3 reads, saw %d", len(s.pages))
	}
}

func TestAppWorkerListLimitReadsOnePage4119(t *testing.T) {
	s := &workerGrantsServer4119{rows: []string{appGrantRow4119("g1", "APP_MEMBERS", ""), appGrantRow4119("g2", "APP_MEMBERS", ""), appGrantRow4119("g3", "APP_MEMBERS", "")}}
	out, _, err := runWorkerGrants4119(t, s, "team", "grant", "app-worker-list", "acme.com:eng", "--limit", "2", "--offset", "1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.pages) != 1 || s.pages[0]["limit"] != float64(2) || s.pages[0]["offset"] != float64(1) {
		t.Fatalf("--limit is one page at the offset: %v", s.pages)
	}
	var got struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	_ = json.Unmarshal([]byte(out), &got)
	if got.Total != 3 || len(got.Items) != 2 {
		t.Fatalf("%s", out)
	}
}

func TestAppWorkerListLimitZeroCountsOnly4119(t *testing.T) {
	s := &workerGrantsServer4119{raw: `{"data":{"appWorkerGrants":{"total":7,"items":[]}}}`}
	out, _, err := runWorkerGrants4119(t, s, "team", "grant", "app-worker-list", "acme.com:eng", "--limit", "0", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal([]byte(out), &got)
	if got["total"] != float64(7) || len(got) != 1 {
		t.Fatalf("count-only JSON %s", out)
	}
	if s.pages[0]["limit"] != float64(0) {
		t.Fatalf("limit 0 must be sent as 0, not omitted: %v", s.pages[0])
	}
}

func TestAppWorkerListFiltersAreSentAsGivenAndRefusedWhenUnknown4119(t *testing.T) {
	s := &workerGrantsServer4119{rows: []string{appGrantRow4119("g1", "TICKER_SUBSCRIBE_WORKERS", "")}}
	if _, _, err := runWorkerGrants4119(t, s, "team", "grant", "app-worker-list", "acme.com:eng", "--name", "TICKER_SUBSCRIBE_WORKERS", "--state", "live", "--json"); err != nil {
		t.Fatal(err)
	}
	if s.pages[0]["name"] != "TICKER_SUBSCRIBE_WORKERS" || s.pages[0]["state"] != "LIVE" {
		t.Fatalf("filters %v", s.pages[0])
	}
	for _, bad := range [][]string{{"--name", "workers_staff_typo"}, {"--name", "WORKERS_STAFF"}, {"--name", "APP_MEMBERS"}, {"--name", "app_members"}, {"--name", ""}, {"--state", "active"}, {"--state", "allowing"}, {"--state", ""}, {"--limit", "-1"}, {"--limit", "-5"}, {"--limit", "1", "--offset", "-1"}} {
		s2 := &workerGrantsServer4119{rows: nil}
		_, _, err := runWorkerGrants4119(t, s2, append([]string{"team", "grant", "app-worker-list", "acme.com:eng"}, bad...)...)
		if err == nil || exitCodeFor(err) != exitcode.Usage {
			t.Errorf("%v: want a usage refusal, got %v", bad, err)
		}
		if len(s2.pages) != 0 {
			t.Errorf("%v: a malformed filter must be refused before any request", bad)
		}
	}
}

// Condition 1: an empty page is not "this App has no grants".
func TestAppWorkerListEmptyPageIsNotNoGrants4119(t *testing.T) {
	s := &workerGrantsServer4119{raw: `{"data":{"appWorkerGrants":{"total":0,"items":[]}}}`}
	out, _, err := runWorkerGrants4119(t, s, "team", "grant", "app-worker-list", "acme.com:eng")
	if err != nil {
		t.Fatal(err)
	}
	low := strings.ToLower(out)
	if strings.Contains(low, "no grants") || strings.Contains(low, "no app grants") || !strings.Contains(low, "none are visible to you") {
		t.Fatalf("an empty page must say none are visible to you, never that the App has none: %q", out)
	}
	js, _, err := runWorkerGrants4119(t, s, "team", "grant", "app-worker-list", "acme.com:eng", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal([]byte(js), &got)
	if got["total"] != float64(0) || !reflect.DeepEqual(got["items"], []any{}) || len(got) != 2 {
		t.Fatalf("--json stays the bare page, items as []: %s", js)
	}
}

// Condition 2: never signed Grants, never active or allowing.
func TestAppWorkerListTextNeverShowsActiveOrAllowing4119(t *testing.T) {
	s := &workerGrantsServer4119{rows: []string{appGrantRow4119("g1", "TICKER_SUBSCRIBE_WORKERS", ""), appGrantRow4119("g2", "TICKER_SUBSCRIBE_WORKERS", "2026-12-05T00:00:00Z")}}
	out, _, err := runWorkerGrants4119(t, s, "team", "grant", "app-worker-list", "acme.com:eng")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"g1", "g2", "TICKER_SUBSCRIBE_WORKERS", "wkr-g1", "2026-12-05T00:00:00Z", "not a signed Grant", "total: 2"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	// #4411: the server's AppGrantName has one value, so the note names no other and no row "allows nothing".
	for _, gone := range []string{"WORKERS_STAFF", "APP_MEMBERS", "allow nothing", "pre-fold"} {
		if strings.Contains(out, gone) {
			t.Errorf("text still mentions %q:\n%s", gone, out)
		}
	}
	head := strings.SplitN(out, "\n", 2)[0]
	for _, bad := range []string{"ACTIVE", "ALLOWS", "STATE", "STATUS"} {
		if strings.Contains(strings.ToUpper(head), bad) {
			t.Errorf("column %q must not exist; only REVOKED tells live from revoked: %q", bad, head)
		}
	}
}

// Condition 3: a server without appWorkerGrants is handled with no trace.
func TestAppWorkerListOnAServerWithoutTheReadIsHandledWithNoTrace4119(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"field missing", `{"errors":[{"message":"Cannot query field \"appWorkerGrants\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`},
		{"type missing too", `{"errors":[{"message":"Unknown type \"AppGrantState\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"appWorkerGrants\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &workerGrantsServer4119{raw: tc.body}
			_, errOut, err := runWorkerGrants4119(t, s, "team", "grant", "app-worker-list", "acme.com:eng")
			if err == nil {
				t.Fatal("no error")
			}
			msg := err.Error() + errOut
			if !strings.Contains(msg, "hadron-server#6159") || !strings.Contains(msg, "does not offer") {
				t.Errorf("the refusal must say the server has no such read and name hadron-server#6159: %q", msg)
			}
			for _, trace := range []string{"GRAPHQL_VALIDATION_FAILED", "Cannot query field", "Unknown type", "graphql:", "goroutine"} {
				if strings.Contains(msg, trace) {
					t.Errorf("a trace leaked (%q): %q", trace, msg)
				}
			}
		})
	}
}

// A server that has the field but lacks an argument or an enum is a different mismatch: it is not
// diagnosed as "does not offer the read" (Gil, #4155 F2).
func TestAppWorkerListAServerMissingOnlyAnArgumentIsNotDiagnosedAsGone4119(t *testing.T) {
	for _, body := range []string{
		`{"errors":[{"message":"Unknown argument \"state\" on field \"Query.appWorkerGrants\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
		`{"errors":[{"message":"Unknown type \"AppGrantState\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Unknown argument \"state\" on field \"Query.appWorkerGrants\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
	} {
		s := &workerGrantsServer4119{raw: body}
		_, errOut, err := runWorkerGrants4119(t, s, "team", "grant", "app-worker-list", "acme.com:eng")
		if err == nil {
			t.Fatal("no error")
		}
		if strings.Contains(err.Error()+errOut, "does not offer") {
			t.Errorf("a server with the field must not be told it lacks it: %v", err)
		}
	}
}

// A refusal that is not the missing read keeps its own mapping: the tolerance is exactly that field.
func TestAppWorkerListOtherRefusalsAreNotReadAsAnOldServer4119(t *testing.T) {
	s := &workerGrantsServer4119{raw: `{"errors":[{"message":"nope","extensions":{"code":"UNAUTHENTICATED"}}]}`}
	_, _, err := runWorkerGrants4119(t, s, "team", "grant", "app-worker-list", "acme.com:eng")
	if err == nil || exitCodeFor(err) != exitcode.AuthRequired {
		t.Fatalf("want exit %d, got %v", exitcode.AuthRequired, err)
	}
}

func TestAppWorkerListHelpNamesTheCaveats4119(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "grant", "app-worker-list", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	h := out.String()
	for _, want := range []string{"retires the App grant record", "not a signed Grant", "none are visible to you", "amalit team grant app-list", "TICKER_SUBSCRIBE_WORKERS"} {
		if !strings.Contains(h, want) {
			t.Errorf("help lacks %q:\n%s", want, h)
		}
	}
	// #4411: the one grant name; no other name, no pre-fold wording, and the example uses the one name.
	for _, gone := range []string{"WORKERS_STAFF", "APP_MEMBERS", "pre-fold", "allow nothing"} {
		if strings.Contains(h, gone) {
			t.Errorf("help still mentions %q:\n%s", gone, h)
		}
	}
}
