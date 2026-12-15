package edge

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// edgeRmDTO is `edge rm --json`. sourceEdgeSetSeq is a pointer with NO
// omitempty: the key is always present, 0 prints as 0, and null means the
// server answered null (the edge was held in a memory other than its source
// node's) or predates removeEdge (hadron-server#6049, cli#3938).
type edgeRmDTO struct {
	Edge             string `json:"edge"`
	Status           string `json:"status"`
	SourceEdgeSetSeq *int   `json:"sourceEdgeSetSeq"`
}

func newCmdRm(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "rm <edge-id>",
		Aliases: []string{"delete"},
		Short:   "Delete an edge (the link only; both nodes stay)",
		Long: `Delete one edge: the link between two nodes. Both nodes stay as they are;
only the link is removed. Find the edge id in the EDGE-ID column of
hadron edge list <node>, or in the output of edge create; an edge URN
(hrn:edge:...) works too.

The deletion is permanent: there is no undo and no edge history to restore it
from. To get the link back, create it again with edge create. You need write
access to the memory the edge belongs to (the one its starting node is in).
Links the platform maintains itself, such as those that anchor a comment, are
refused.

On a terminal it first asks "Delete edge <edge-id>? This cannot be undone.
(y/N)". Without a terminal (a script or an AI agent) pass --yes; otherwise it
deletes nothing and exits 2. On success it prints "✓ Deleted edge <edge-id>".

With --json it prints {"edge": <edge-id>, "status": "deleted", "sourceEdgeSetSeq":
<n or null>}. sourceEdgeSetSeq is the starting node's edge-set marker after this
delete: compare it with the edgeSetSeq of a node read (hadron node get --json),
and a read whose edgeSetSeq is at least as large already reflects the delete. 0
is a real marker (no edge change recorded before this one). null means the edge
was held in a different memory than its starting node (the marker does not count
those) or the server is older than the marker: re-read the node's edges.`,
		Example: `  hadron edge list start-here -m hrn:mem:acme.com:kb
  hadron edge rm 019f0c2a5e7b7d3e9a1c4b6d8e0f2a35
  hadron edge rm 019f0c2a5e7b7d3e9a1c4b6d8e0f2a35 --yes --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			if err := cmdutil.ConfirmDeletion(f.IOStreams, yes, "edge "+args[0]); err != nil {
				return err
			}
			seq, err := api.RemoveEdgeOrDelete(cmd.Context(), client, args[0])
			if err != nil {
				return api.MapError(err)
			}
			dto := edgeRmDTO{Edge: args[0], Status: "deleted", SourceEdgeSetSeq: seq}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ Deleted edge %s\n", args[0])
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "delete without asking (required when not on a terminal)")
	return cmd
}
