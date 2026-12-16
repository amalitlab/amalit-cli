package node

import (
	"encoding/json"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#4091: a single-node `node get` reads the revision and its stamps in the
// SAME request as the content, instead of one revision read before the content
// and another after it (readConsistently, which the several-ref and prefix
// forms still use, unchanged).
//
// Why one request is as consistent as the bracket: the server resolves
// Node.revision against the node state selected in the same request, and
// answers a newer number only when the content still matches
// (reconciledNodeForParent / resolveNodeRevision in hadron-server). The
// revision, the authorship, validation and approval lines and the content are
// therefore one snapshot, so the printed revision is the printed content's.
//
// A server that predates any of the fields refuses the whole document by name.
// That, and only that, sends the read back to the bracket.

// fetchLiveNode reads one node, with its revision and stamps, in one request.
// ok is false (and the caller falls back to the bracketed read) when the server
// refuses the revision, authorship, validation or approval fields by name; any
// other failure is the command's error.
func fetchLiveNode(cmd *cobra.Command, client graphql.Client, id string, raw bool) (dto *nodeDetailDTO, ok bool, err error) {
	var node *gen.GetNodeLiveNode
	if raw {
		resp, e := gen.GetNodeLiveRaw(cmd.Context(), client, id)
		if e != nil {
			if isUnknownContentValidationProjection(e) {
				return nil, false, nil
			}
			return nil, false, api.MapError(e)
		}
		node = resp.Node
	} else {
		resp, e := gen.GetNodeLive(cmd.Context(), client, id)
		if e != nil {
			if isUnknownContentValidationProjection(e) {
				return nil, false, nil
			}
			return nil, false, api.MapError(e)
		}
		node = resp.Node
	}
	if node == nil {
		return nil, true, exitcode.Newf(exitcode.NotFound, "node not found, or not readable by you (the ref given is not shown)")
	}
	base, err := liveAsGetNode(node)
	if err != nil {
		return nil, true, err
	}
	d := detailDTO(base)
	rev := node.Revision
	d.Revision = &rev
	if node.Authorship != nil {
		d.Authorship = authorshipFrom(&node.Authorship.NodeAuthorshipFields)
	}
	if node.ContentValidation != nil {
		d.ContentValidation = contentValidationCheckedFrom(&node.ContentValidation.NodeContentValidationCheckedFields) // sets authorCheck, null when the server says unknown
	}
	if node.ApprovalStatus != nil {
		d.ApprovalStatus = approvalStatusFrom(&node.ApprovalStatus.NodeApprovalStatusFields)
	}
	return &d, true, nil
}

// liveAsGetNode views the live read as the GetNode type detailDTO renders.
// The two selections are identical apart from the revision block (pinned by
// TestLiveReadSelectionMatches4091), so the JSON of one decodes into the other
// and the extra fields are dropped; a hand-copied mapping of ~40 fields and
// nested edge types would be the place a future field is forgotten.
func liveAsGetNode(n *gen.GetNodeLiveNode) (*gen.GetNodeNode, error) {
	b, err := json.Marshal(n)
	if err != nil {
		return nil, exitcode.Newf(exitcode.Error, "could not read the node: %v", err)
	}
	var out gen.GetNodeNode
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, exitcode.Newf(exitcode.Error, "could not read the node: %v", err)
	}
	return &out, nil
}
