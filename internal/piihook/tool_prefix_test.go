package piihook

import (
	"context"
	"testing"
)

func TestSameTool(t *testing.T) {
	for _, c := range []struct {
		entry, tool string
		want        bool
	}{
		{"Read", "Read", true},
		{"hadron_find_nodes", "amalit_find_nodes", true},
		{"amalit_find_nodes", "hadron_find_nodes", true},
		{"hadron_find_nodes", "hadron_find_nodes", true},
		{"hadron_find_nodes", "mcp__hadron__amalit_find_nodes", false}, // a bare name is not an MCP name: unchanged
		{"mcp__hadron__hadron_get_node", "mcp__hadron__amalit_get_node", true},
		{"hadron_find_nodes", "amalit_get_node", false},
		{"hadron_find_nodes", "xhadron_find_nodes", false},
		{"Read", "Write", false},
	} {
		if got := SameTool(c.entry, c.tool); got != c.want {
			t.Errorf("SameTool(%q, %q) = %v, want %v", c.entry, c.tool, got, c.want)
		}
	}
}

func TestListPathsToolPrefix(t *testing.T) {
	l := List{Revision: 1, Entries: []Entry{{"TOOL", "hadron_get_node"}}}
	_, record, _ := l.paths(context.Background(), Call{Tool: "amalit_get_node"}, func(s string) string { return s })
	if !record {
		t.Fatal("a hadron_ TOOL entry must match an amalit_ call")
	}
	_, record, _ = l.paths(context.Background(), Call{Tool: "amalit_find_nodes"}, func(s string) string { return s })
	if record {
		t.Fatal("a different tool must not match")
	}
}
