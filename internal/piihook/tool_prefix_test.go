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
		{"xhadron_a", "xamalit_a", false},                         // the prefix counts only at the start of the name (cli#4342)
		{"mcp__hadron__hadron_a", "mcp__amalit__hadron_a", false}, // the MCP server segment is not normalised today (cli#4358)
		{"mcp__hadron__hadron_a", "mcp__hadron__amalit_a", true},  // only the tool name after the last "__" is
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

// cli#4342: the reverse direction (an amalit_ entry, a hadron_ call) is the same tool, and a PATH entry is never a
// tool: the Kind == "TOOL" guard decides, not the pattern.
func TestListPathsToolPrefixDirections4342(t *testing.T) {
	same := func(s string) string { return s }
	for _, c := range []struct {
		name  string
		entry Entry
		tool  string
		want  bool
	}{
		{"amalit entry, hadron call", Entry{"TOOL", "amalit_get_node"}, "hadron_get_node", true},
		{"hadron entry, amalit call", Entry{"TOOL", "hadron_get_node"}, "amalit_get_node", true},
		{"PATH entry named like the tool, amalit call", Entry{"PATH", "hadron_a"}, "amalit_a", false},
		{"PATH entry named like the tool, hadron call", Entry{"PATH", "amalit_a"}, "hadron_a", false},
		{"PATH entry equal to the tool", Entry{"PATH", "amalit_a"}, "amalit_a", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := List{Revision: 1, Entries: []Entry{c.entry}}
			_, record, _ := l.paths(context.Background(), Call{Tool: c.tool}, same)
			if record != c.want {
				t.Fatalf("record=%v want %v", record, c.want)
			}
		})
	}
}
