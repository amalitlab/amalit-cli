package node

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// selectionOf returns the lines of the `node(ref: $ref…) {` selection inside
// the named operation, without comments or blank lines.
func selectionOf(t *testing.T, file, op string) []string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	start := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "query "+op+"(") {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatalf("operation %s not found in %s", op, file)
	}
	open := regexp.MustCompile(`^  node\(ref: \$ref`)
	var out []string
	in := false
	for _, l := range lines[start:] {
		if !in {
			in = open.MatchString(l)
			continue
		}
		if l == "  }" {
			return out
		}
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		out = append(out, t)
	}
	t.Fatalf("selection of %s not closed", op)
	return nil
}

// cli#4091: GetNodeLive is GetNode's selection plus the revision block, and
// GetNodeLiveRaw is GetNodeRaw's. liveAsGetNode decodes one into the other and
// drops what the target lacks, so a field added to GetNode and forgotten in the
// live read would silently print as absent. This is the guard.
func TestLiveReadSelectionMatches4091(t *testing.T) {
	const queries = "../../api/queries/"
	extra := []string{
		"revision",
		"authorship { ...NodeAuthorshipFields }",
		"contentValidation { ...NodeContentValidationCheckedFields }",
		"approvalStatus { ...NodeApprovalStatusFields }",
	}
	for _, c := range []struct{ plain, live string }{{"GetNode", "GetNodeLive"}, {"GetNodeRaw", "GetNodeLiveRaw"}} {
		want := append(selectionOf(t, queries+"nodes.graphql", c.plain), extra...)
		got := selectionOf(t, queries+"node_get_live_4091.graphql", c.live)
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s drifted from %s:\n--- want\n%s\n--- got\n%s", c.live, c.plain, strings.Join(want, "\n"), strings.Join(got, "\n"))
		}
	}
}
