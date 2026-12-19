package api

import (
	"strings"
	"testing"
)

const hasMoreRefusal4107 = `{"message":"Cannot query field \"hasMore\" on type \"FindNodesResult\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}`

const findPayload4107 = `{"findNodes":{"total":null,"hasMore":%s,"degraded":null,"reason":null,"hits":[{"score":null,"node":{"id":"n1","loc":"a:b","name":"A"}}]}}`

// cli#4107: the page carries the envelope's hasMore, true, false or nil, through FindNodes.
func TestFindNodesCarriesHasMore4107(t *testing.T) {
	for _, tc := range []struct {
		wire string
		want string
	}{{"true", "true"}, {"false", "false"}, {"null", "nil"}} {
		srv, _, _ := searchFallbackServer3529(t, func(string) string {
			return `{"data":` + strings.Replace(findPayload4107, "%s", tc.wire, 1) + `}`
		})
		c, err := NewClient(srv.URL, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		page, err := FindNodes(t.Context(), c, nil, nil, nil, nil, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := "nil"
		if page.HasMore != nil {
			got = map[bool]string{true: "true", false: "false"}[*page.HasMore]
		}
		if got != tc.want || len(page.Nodes) != 1 {
			t.Fatalf("wire %s: HasMore=%s nodes=%d, want %s and 1 node", tc.wire, got, len(page.Nodes), tc.want)
		}
	}
}

// cli#4107: a server that does not know hasMore (before hadron-server#7166) still lists: one retry without the
// field, the page has HasMore nil (so PageNodes keeps the empty-page rule), and a second page is asked once, not twice.
func TestFindNodesAgainstAnOlderServerRetriesWithoutHasMore4107(t *testing.T) {
	srv, queries, n := searchFallbackServer3529(t, func(q string) string {
		if strings.Contains(q, "hasMore") {
			return `{"errors":[` + hasMoreRefusal4107 + `]}`
		}
		return `{"data":{"findNodes":{"total":null,"degraded":null,"reason":null,"hits":[]}}}`
	})
	c, err := NewClient(srv.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		page, err := FindNodes(t.Context(), c, nil, nil, nil, nil, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if page.HasMore != nil {
			t.Fatalf("an older server answers no hasMore, got %v", *page.HasMore)
		}
	}
	if got := n.Load(); got != 3 {
		t.Fatalf("made %d requests, want 3 (refused, retried, then one for the second page: the refusal is remembered)", got)
	}
	for i, q := range queries()[1:] {
		if strings.Contains(q, "hasMore") {
			t.Fatalf("request %d still selects hasMore", i+2)
		}
	}
}

// cli#4107: any other validation refusal is not swallowed: no retry, the error comes back.
func TestFindNodesDoesNotRetryAnotherRefusal4107(t *testing.T) {
	srv, _, n := searchFallbackServer3529(t, func(string) string {
		return `{"errors":[{"message":"Cannot query field \"total\" on type \"FindNodesResult\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	})
	c, err := NewClient(srv.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := FindNodes(t.Context(), c, nil, nil, nil, nil, nil, nil, nil); err == nil {
		t.Fatal("want the refusal back")
	}
	if got := n.Load(); got != 1 {
		t.Fatalf("made %d requests, want 1", got)
	}
}
