package node

import (
	"bytes"
	"encoding/json"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4091: a single-node `node get` reads the revision and its stamps in the
// SAME request as the content, instead of one revision read before the content
// and another after it (readConsistently, which the several-ref and prefix
// forms still use, unchanged).
//
// Why one request is as consistent as the bracket. On hadron-server main
// (f2d0c42f6f) all four fields are resolved against the SELECTED parent node,
// not re-read independently:
//   - Node.revision is resolveNodeRevision, which calls reconciledNodeForParent
//     (resolvers.nodeRevision.ts), memoised per request by the parent OBJECT;
//   - Node.authorship calls reconciledNodeForParent itself and returns null
//     rather than attribute a state it cannot verify (resolvers.types.ts);
//   - Node.contentValidation awaits Node.revision first and re-queries with the
//     corrected number when a reconcile advanced it;
//   - approvalStatus awaits resolveNodeRevision and reloads its columns when the
//     number moved (resolvers.nodeApproval.ts).
// The revision, the stamps and the content are therefore one snapshot, so the
// printed revision is the printed content's. What this client cannot detect is a
// server that has the fields but lacks that reconcile; it has the same trust in
// the server the bracket had (the bracket compared two answers of the same
// Node.revision resolver). The oldest server release that carries the reconcile
// is not established here.
//
// A server that predates any of the fields refuses the whole document by name.
// That, and only that, sends the read back to the bracket.

// fetchLiveNode reads one node, with its revision and stamps, in one request.
// ok is false (and the caller falls back to the bracketed read) when the server
// refuses the revision, authorship, validation or approval fields by name; any
// other failure is the command's error.
func isUnknownLiveReadField(err error) bool { return isUnknownContentValidationProjection(err) }

func fetchLiveNode(cmd *cobra.Command, client graphql.Client, id string, raw bool) (dto *nodeDetailDTO, ok bool, err error) {
	var node *gen.GetNodeLiveNode
	if raw {
		resp, e := gen.GetNodeLiveRaw(cmd.Context(), client, id)
		if e != nil {
			if isUnknownLiveReadField(e) {
				return nil, false, nil
			}
			return nil, false, api.MapError(e)
		}
		node = resp.Node
	} else {
		resp, e := gen.GetNodeLive(cmd.Context(), client, id)
		if e != nil {
			if isUnknownLiveReadField(e) {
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
	if err := attachEdges(cmd, client, &d); err != nil {
		return nil, true, err
	}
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
	// HTML escaping off: data, properties and edge data are json.RawMessage, and the
	// default encoder would rewrite < > & inside them as \u003c \u003e \u0026, so the
	// bytes would no longer be the server's.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(n); err != nil {
		return nil, exitcode.Newf(exitcode.Error, "could not read the node: %v", err)
	}
	var out gen.GetNodeNode
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		return nil, exitcode.Newf(exitcode.Error, "could not read the node: %v", err)
	}
	return &out, nil
}
