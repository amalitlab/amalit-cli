package spec

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// cli#4708: the frame lint reads its type templates from an address it builds itself. Until the LAST server has
// moved its org root to amalit.ai, that address is under hadronmemory.com, the one root every server resolves; the
// memory being linted may still be named by either root. Flips when the last server has moved (a follow-up issue).
func TestFrameTemplateAddressIsBuiltUnderHadronmemory4708(t *testing.T) {
	source, _, node := frameFixture2018(t)
	var refs []string
	client := corpusReadClient(func(req *graphql.Request, resp *graphql.Response) error {
		b, _ := json.Marshal(req.Variables)
		var v struct{ Ref string }
		_ = json.Unmarshal(b, &v)
		refs = append(refs, v.Ref)
		n := &gen.GetSpecNodeRawNode{}
		if strings.HasSuffix(v.Ref, ":template") {
			n.Content = &source
		}
		resp.Data.(*gen.GetSpecNodeRawResponse).Node = n
		return nil
	})
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	for _, mem := range []string{"ama:mem:us.amalit.ai:specs", "ama:mem:hadronmemory.com:specs"} {
		refs = nil
		if _, err := lintFrames(cmd, client, mem, []specNode{node}); err != nil {
			t.Fatal(err)
		}
		if len(refs) == 0 {
			t.Fatalf("%s: no template read", mem)
		}
		for _, ref := range refs {
			if strings.HasSuffix(ref, ":template") && !strings.HasPrefix(ref, "ama:node:hadronmemory.com:specs-engineer-system:") {
				t.Errorf("%s: template read from %q, want it under hadronmemory.com", mem, ref)
			}
		}
	}
}
