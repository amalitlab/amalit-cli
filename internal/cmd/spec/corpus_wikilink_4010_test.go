package spec

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
)

// cli#4010: a wikilink is a spec reference with its own kind
// (cor:spc:020:04), and the help of both reference commands says so.
func TestReferenceHelpNamesWikilinks4010(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	f := &cmdutil.Factory{}
	for name, c := range map[string]struct {
		long string
		want []string
	}{
		"backlinks": {newCmdBacklinks(f).Long, []string{
			"every node URN or wikilink in the corpus text",
			"A wikilink holding a full node URN is listed once, as WIKILINK.",
			`a link label like "[pas:010:01]") is not a reference`,
		}},
		"unresolved": {newCmdUnresolved(f).Long, []string{
			"a node URN, wikilink or edge",
			"A wikilink written without hrn:node: whose target you can't open is listed as MISSING",
			"MISSING does not prove that nothing is there",
		}},
	} {
		for _, want := range c.want {
			if !strings.Contains(flat(c.long), want) {
				t.Errorf("spec %s --help lacks %q:\n%s", name, want, c.long)
			}
		}
	}
}

// cli#4010: the lint message names the reference by its kind, never by its
// field alone. URN and both edge fields are the controls.
func TestUnresolvedFindingNamesTheReferenceKind4010(t *testing.T) {
	for _, c := range []struct{ kind, field, want string }{
		{"WIKILINK", "content", "refers to pas:020, which has no spec (a wikilink in its content)"},
		{"URN", "content", "refers to pas:020, which has no spec (a URN in its content)"},
		{"EDGE", "edge", "refers to pas:020, which has no spec (an edge)"},
		{"EDGE", "pendingEdge", "refers to pas:020, which has no spec (a pending edge)"},
	} {
		page := `{"specUnresolvedReferencesPage":{"total":1,"hasMore":false,"items":[{"kind":"` + c.kind +
			`","field":"` + c.field + `","reason":"MISSING","sourceLoc":"pas:010","sourceNodeId":"n1","targetLoc":"pas:020","text":"x"}]}}`
		client := corpusReadClient(func(_ *graphql.Request, resp *graphql.Response) error {
			return json.Unmarshal([]byte(page), resp.Data)
		})
		got, err := unresolvedFindings(context.Background(), client, "hrn:mem:example:specs", map[string]bool{"pas:010": true})
		if err != nil || len(got) != 1 {
			t.Fatalf("%s/%s: findings=%v err=%v", c.kind, c.field, got, err)
		}
		if got[0].Message != c.want || got[0].Rule != "unresolved-reference" || got[0].Severity != sevWarning {
			t.Errorf("%s/%s: got %+v, want message %q", c.kind, c.field, got[0], c.want)
		}
	}
}
