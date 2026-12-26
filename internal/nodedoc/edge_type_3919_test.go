package nodedoc

import (
	"strings"
	"testing"
)

// cli#3919 (item 7): the frontmatter edge entry carries the edge's type. The
// default (relation) and an unanswered type are left out, so an export of
// ordinary edges is byte-for-byte what it was; any other type round-trips.
func TestFrontmatterEdgeCarriesItsType3919(t *testing.T) {
	doc := &Document{
		ID: "n-1", Loc: "guide:intro", Name: "Intro", MemoryURN: "acme.com:kb",
		Edges: []Edge{
			{TargetID: "t1", TargetLoc: "a", Name: "uses", Type: "depends-on"},
			{TargetID: "t2", TargetLoc: "b", Name: "plain", Type: "relation"},
			{TargetID: "t3", TargetLoc: "c", Name: "unknown"},
		},
	}
	md, err := RenderMarkdown(doc, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(md, "type: "); got != 1 || !strings.Contains(md, "type: depends-on") {
		t.Errorf("only the non-default type is written, once:\n%s", md)
	}
	back, err := ParseMarkdown([]byte(md))
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, e := range back.Edges {
		types = append(types, e.Type)
	}
	if strings.Join(types, ",") != "depends-on,," {
		t.Errorf("types after a round trip = %q, want depends-on then two empty (relation)", types)
	}
}
