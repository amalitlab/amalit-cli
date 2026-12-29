package api

import (
	"context"
	"encoding/json"

	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// EdgeEnd is the far node of an edge row: the target of an outgoing edge, the
// source of an incoming one.
type EdgeEnd struct {
	ID       string
	Name     string
	Loc      string
	URN      string
	MemoryID string
}

// Edge is one edge of a node, as the commands read it. Target is set on a row
// of the outgoing list and Source on a row of the incoming list; either is nil
// when the far node is deleted or its memory is unreadable.
type Edge struct {
	Type       string
	ID         string
	Name       *string
	Loc        string
	IsRunnable *bool
	Priority   int
	Data       *json.RawMessage
	Target     *EdgeEnd
	Source     *EdgeEnd
}

// NodeEdges is a node's complete edge lists.
type NodeEdges struct {
	Outgoing []*Edge
	Incoming []*Edge
}

func edgeFromRow(r gen.EdgeRow) *Edge {
	return &Edge{Type: r.Type, ID: r.Id, Name: r.Name, Loc: r.Loc, IsRunnable: r.IsRunnable, Priority: r.Priority, Data: r.Data}
}

// ReadNodeEdges reads every edge of a node, in the server's order (loc, then
// id), through Node.outgoingEdgesPage and Node.incomingEdgesPage: pages of
// PageSize until hasMore is false, at most MaxPages per direction (a longer
// list is a loud error, never a short one). A server without the page fields
// is detected once by PageFieldsSupported and answers through the old fields,
// which list the whole set. A node the caller cannot read answers empty lists:
// the commands read the node itself first and report it missing there.
func ReadNodeEdges(ctx context.Context, client graphql.Client, ref string) (*NodeEdges, error) {
	paged, err := PageFieldsSupported(ctx, client)
	if err != nil {
		return nil, err
	}
	if !paged {
		return readNodeEdgesLegacy(ctx, client, ref)
	}
	first, err := gen.NodeEdgesPages(ctx, client, ref, PageSize, 0, PageSize, 0)
	if err != nil {
		return nil, err
	}
	out := &NodeEdges{Outgoing: []*Edge{}, Incoming: []*Edge{}}
	if first == nil || first.Node == nil {
		return out, nil
	}
	op, ip := first.Node.OutgoingEdgesPage, first.Node.IncomingEdgesPage
	if op == nil || ip == nil {
		return nil, errNoPage
	}
	for _, e := range op.Items {
		if e == nil {
			return nil, errNoPage
		}
		row := edgeFromRow(e.EdgeRow)
		row.Target = endOf(e.Target)
		out.Outgoing = append(out.Outgoing, row)
	}
	for _, e := range ip.Items {
		if e == nil {
			return nil, errNoPage
		}
		row := edgeFromRow(e.EdgeRow)
		row.Source = endOfIncoming(e.Source)
		out.Incoming = append(out.Incoming, row)
	}
	if op.HasMore {
		more, err := ReadAllPages(ctx, "outgoing edges of "+ref, func(from int) ([]*Edge, bool, error) {
			r, err := gen.NodeEdgesPages(ctx, client, ref, PageSize, len(out.Outgoing)+from, 0, 0)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.Node == nil || r.Node.OutgoingEdgesPage == nil {
				return nil, false, errNoPage
			}
			rows := make([]*Edge, 0, len(r.Node.OutgoingEdgesPage.Items))
			for _, e := range r.Node.OutgoingEdgesPage.Items {
				if e == nil {
					return nil, false, errNoPage
				}
				row := edgeFromRow(e.EdgeRow)
				row.Target = endOf(e.Target)
				rows = append(rows, row)
			}
			return rows, r.Node.OutgoingEdgesPage.HasMore, nil
		})
		if err != nil {
			return nil, err
		}
		out.Outgoing = append(out.Outgoing, more...)
	}
	if ip.HasMore {
		more, err := ReadAllPages(ctx, "incoming edges of "+ref, func(from int) ([]*Edge, bool, error) {
			r, err := gen.NodeEdgesPages(ctx, client, ref, 0, 0, PageSize, len(out.Incoming)+from)
			if err != nil {
				return nil, false, err
			}
			if r == nil || r.Node == nil || r.Node.IncomingEdgesPage == nil {
				return nil, false, errNoPage
			}
			rows := make([]*Edge, 0, len(r.Node.IncomingEdgesPage.Items))
			for _, e := range r.Node.IncomingEdgesPage.Items {
				if e == nil {
					return nil, false, errNoPage
				}
				row := edgeFromRow(e.EdgeRow)
				row.Source = endOfIncoming(e.Source)
				rows = append(rows, row)
			}
			return rows, r.Node.IncomingEdgesPage.HasMore, nil
		})
		if err != nil {
			return nil, err
		}
		out.Incoming = append(out.Incoming, more...)
	}
	return out, nil
}

func readNodeEdgesLegacy(ctx context.Context, client graphql.Client, ref string) (*NodeEdges, error) {
	r, err := gen.NodeEdgesLegacy(ctx, client, ref)
	if err != nil {
		return nil, err
	}
	out := &NodeEdges{Outgoing: []*Edge{}, Incoming: []*Edge{}}
	if r == nil || r.Node == nil {
		return out, nil
	}
	for _, e := range r.Node.OutgoingEdges {
		if e == nil {
			return nil, errNoPage
		}
		row := edgeFromRow(e.EdgeRow)
		if t := e.Target; t != nil {
			row.Target = &EdgeEnd{ID: t.Id, Name: t.Name, Loc: t.Loc, URN: t.Urn, MemoryID: t.MemoryId}
		}
		out.Outgoing = append(out.Outgoing, row)
	}
	for _, e := range r.Node.IncomingEdges {
		if e == nil {
			return nil, errNoPage
		}
		row := edgeFromRow(e.EdgeRow)
		if s := e.Source; s != nil {
			row.Source = &EdgeEnd{ID: s.Id, Name: s.Name, Loc: s.Loc, URN: s.Urn, MemoryID: s.MemoryId}
		}
		out.Incoming = append(out.Incoming, row)
	}
	return out, nil
}

var errNoPage = exitcode.Newf(exitcode.Unavailable, "the server answered an edge page with a missing page or row; no complete edge list was read")

func endOf(t *gen.NodeEdgesPagesNodeOutgoingEdgesPageNodeEdgesPageItemsEdgeTargetNode) *EdgeEnd {
	if t == nil {
		return nil
	}
	return &EdgeEnd{ID: t.Id, Name: t.Name, Loc: t.Loc, URN: t.Urn, MemoryID: t.MemoryId}
}

func endOfIncoming(s *gen.NodeEdgesPagesNodeIncomingEdgesPageNodeEdgesPageItemsEdgeSourceNode) *EdgeEnd {
	if s == nil {
		return nil
	}
	return &EdgeEnd{ID: s.Id, Name: s.Name, Loc: s.Loc, URN: s.Urn, MemoryID: s.MemoryId}
}
