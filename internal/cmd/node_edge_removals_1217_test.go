package cmd

import (
	"encoding/json"
	"testing"
)

// cli#1217, kept under cli#4515: --limit 0 is sent as 0 and not refused or rewritten by the CLI. The server owns what
// a page of 0 or of more than 200 means (it caps a page at 200), so the CLI mirrors neither. Behaviour control.
func TestNodeEdgeRemovalsLimitZeroSentVerbatim(t *testing.T) {
	gql, captured := captureGraphQL(t, map[string]string{
		"ResolveUrn":           `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`,
		"NodeEdgeRemovalsPage": `{"data":{"nodeEdgeRemovalsPage":{"total":0,"hasMore":false,"items":[]}}}`,
	})
	if _, _, err := runEdgeRemovals(t, gql.URL, "--limit", "0"); err != nil {
		t.Fatalf("node edge-removals --limit 0: %v", err)
	}
	var vars struct {
		Limit *int `json:"limit"`
	}
	if err := json.Unmarshal(captured["NodeEdgeRemovalsPage"], &vars); err != nil {
		t.Fatalf("variables: %v", err)
	}
	if vars.Limit == nil || *vars.Limit != 0 {
		t.Errorf("--limit 0 must be sent as limit: 0, got %v", vars.Limit)
	}
}
