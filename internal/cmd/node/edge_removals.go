package node

import (
	"context"
	"fmt"
	"io"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// edgeRemovalDTO is the stable --json shape for one hard-delete edge-removal
// audit entry (#1160). EdgeLoc and TargetLoc are nullable BY CONCEALMENT, not
// by absence: the server nulls them when the caller cannot read the memory the
// deleted target lived in, so null is honest data and must survive to the JSON
// output — never an empty string.
type edgeRemovalDTO struct {
	ID        string  `json:"id"`
	CreatedAt string  `json:"createdAt"`
	EdgeLoc   *string `json:"edgeLoc"`
	EdgeName  *string `json:"edgeName"`
	Reason    string  `json:"reason"`
	RemovedBy *string `json:"removedBy"`
	TargetID  string  `json:"targetId"`
	TargetLoc *string `json:"targetLoc"`
}

// edgeRemovalsDefaultLimit is the page `node edge-removals` asks for when
// --limit is unset, matching the server's own default (cli#967: hidden
// defaults stay at 20 or less, and the CLI names the page it asked for).
const edgeRemovalsDefaultLimit = 20

func newCmdEdgeRemovals(f *cmdutil.Factory) *cobra.Command {
	var memory string
	var limit, offset int
	cmd := &cobra.Command{
		Use:   "edge-removals <node-urn> | <loc> -m <memory> | <node-id>",
		Short: "List the edges a hard delete removed from this node",
		Long: `List the audit entries a HARD delete left on this node when it removed
edges the node held to the deleted target: one entry per removed
edge, newest first. A soft delete keeps its edges and records nothing.

An entry names the removed edge (its loc and name), the deleted target (its
stable id and loc), why, who deleted it, and when. The target's loc — and the
removed edge's loc, which is derived from it — are withheld (null) when you
cannot read the memory the target lived in.

20 are listed unless --limit says otherwise (the server serves at most 200 a
page). stderr says "showing a-b of N" with the real total and, when more exist,
"more: --offset N"; --offset pages on, so the whole trail is reached by
repeating with the offset it names. A page is the whole trail only when stderr
names no continuation. The trail is newest first and pages are not a snapshot: a
removal recorded while you page moves the later entries, so a repeat or a gap
is possible between pages. Needs a server that has the nodeEdgeRemovalsPage
field; an older one refuses it. --limit 0 asks for no entries and
reports only the total; the server caps a page at 200.`,
		Example: `  amalit node edge-removals hrn:node:hadronmemory.com:dev:start-here
  amalit node edge-removals start-here -m hrn:mem:hadronmemory.com:dev --limit 5 --json
  amalit node edge-removals hrn:node:hadronmemory.com:dev:start-here --offset 20`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			memory = cmdutil.MemoryOrActive(f, cmd, memory, args...)
			if limit < 0 {
				return exitcode.Newf(exitcode.Usage, "limit must be non-negative")
			}
			if offset < 0 {
				return exitcode.Newf(exitcode.Usage, "offset must be non-negative")
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			ref, err := revisionNodeRef(cmd, client, memory, args[0])
			if err != nil {
				return err
			}
			// cli#4515: nodeEdgeRemovalsPage carries the real total and an offset, so the
			// trail can be paged to its end, as `node revision list` does (cli#1339). An
			// unset --limit still sends the explicit default (cli#967); stdout and --json
			// stay the bare array. The continuation follows hasMore, never the page length.
			if !cmd.Flags().Changed("limit") {
				limit = edgeRemovalsDefaultLimit
			}
			dtos, total, hasMore, err := readEdgeRemovalPage(cmd.Context(), client, ref, limit, offset)
			if err != nil {
				return err
			}
			switch {
			case len(dtos) == 0 && limit == 0:
				// --limit 0 asks for no entries, only the total: a valid ask (cli#1217), answered once, with no continuation.
				_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "--limit 0 asks for no entries; the trail holds %d.\n", total)
			case len(dtos) == 0:
				_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "No edge-removal entries at offset %d (total %d).\n", offset, total)
			default:
				_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "showing %d-%d of %d\n", offset+1, offset+len(dtos), total)
			}
			// A continuation names an offset that moves: with no rows on this page there is none to name.
			if hasMore && len(dtos) > 0 {
				_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "more: --offset %d\n", offset+len(dtos))
			}
			return output.Write(f.IOStreams, f.JSON, dtos, func(w io.Writer) error {
				t := output.NewTable(w, "WHEN", "EDGE", "EDGE-NAME", "TARGET-ID", "TARGET-LOC", "REASON", "REMOVED-BY")
				for _, d := range dtos {
					t.Row(
						output.SafeCell(d.CreatedAt),
						output.SafeCell(withheldCell(d.EdgeLoc)),
						output.SafeCell(output.Dash(d.EdgeName)),
						output.SafeCell(d.TargetID),
						output.SafeCell(withheldCell(d.TargetLoc)),
						output.SafeCell(d.Reason),
						output.SafeCell(output.Dash(d.RemovedBy)),
					)
				}
				return t.Flush()
			})
		},
	}
	cmd.Flags().StringVarP(&memory, "memory", "m", "", "memory (hrn:mem:<root>:<slug>) to resolve a bare <loc> against; defaults to the active memory (memory set-active)")
	cmd.Flags().IntVar(&limit, "limit", 0, "max entries to return (default 20; 0 reports only the total; the server caps a page at 200)")
	cmd.Flags().IntVar(&offset, "offset", 0, "entries to skip (nonnegative), to reach the next page")
	return cmd
}

// withheldCell renders a loc the server withheld — null because the caller
// cannot read the memory the deleted target lived in — as an explicit marker
// rather than a blank that reads as missing data. Distinct from Dash: a nil
// here is concealment (the entry exists, the address does not), not absence.
func withheldCell(s *string) string {
	if s == nil {
		return "(withheld)"
	}
	return *s
}

// readEdgeRemovalPage reads one page. A page or an entry the server answers as null is an error, never a panic or an
// empty answer: the caller would otherwise take it for a trail with nothing in it.
func readEdgeRemovalPage(ctx context.Context, client graphql.Client, ref string, limit, offset int) ([]edgeRemovalDTO, int, bool, error) {
	resp, err := gen.NodeEdgeRemovalsPage(ctx, client, ref, &limit, &offset)
	if err != nil {
		return nil, 0, false, api.MapError(err)
	}
	page := resp.NodeEdgeRemovalsPage
	if page == nil {
		return nil, 0, false, exitcode.Newf(exitcode.Error, "the server answered the edge-removals read with no page")
	}
	dtos := []edgeRemovalDTO{}
	for _, r := range page.Items {
		if r == nil {
			return nil, 0, false, exitcode.Newf(exitcode.Error, "the server answered the edge-removals read with an empty entry")
		}
		dtos = append(dtos, edgeRemovalDTO{
			ID:        r.Id,
			CreatedAt: r.CreatedAt,
			EdgeLoc:   r.EdgeLoc,
			EdgeName:  r.EdgeName,
			Reason:    r.Reason,
			RemovedBy: r.RemovedBy,
			TargetID:  r.TargetId,
			TargetLoc: r.TargetLoc,
		})
	}
	// A page that says more follows but brought nothing names an offset that cannot advance: malformed, not an empty trail.
	if len(dtos) == 0 && page.HasMore && limit > 0 {
		return nil, 0, false, exitcode.Newf(exitcode.Error, "the server answered the edge-removals read with no entry but says more follow")
	}
	return dtos, page.Total, page.HasMore, nil
}
