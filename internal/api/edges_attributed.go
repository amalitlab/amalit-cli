package api

import (
	"context"

	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

type (
	// AttributedOut and AttributedIn are the rows `edge list <node>` prints: an edge with who made and last changed it.
	AttributedOut = gen.NodeEdgesAttributedNodeOutgoingEdgesEdge
	AttributedIn  = gen.NodeEdgesAttributedNodeIncomingEdgesEdge
)

// AttributedEdges is a node's complete edge lists with attribution; Found is false when the node is not readable.
type AttributedEdges struct {
	Found    bool
	Outgoing []*AttributedOut
	Incoming []*AttributedIn
}

// ReadNodeEdgesAttributed reads every edge of a node with its attribution through the page fields, to the end, or
// through the old fields on a server without them (cli#4633; see ReadNodeEdges).
func ReadNodeEdgesAttributed(ctx context.Context, client graphql.Client, ref string) (*AttributedEdges, error) {
	paged, err := PageFieldsSupported(ctx, client)
	if err != nil {
		return nil, err
	}
	if !paged {
		r, err := gen.NodeEdgesAttributed(ctx, client, ref)
		if err != nil {
			return nil, err
		}
		if r == nil || r.Node == nil {
			return &AttributedEdges{Outgoing: []*AttributedOut{}, Incoming: []*AttributedIn{}}, nil
		}
		return &AttributedEdges{Found: true, Outgoing: r.Node.OutgoingEdges, Incoming: r.Node.IncomingEdges}, nil
	}
	outRows, inRows, found, err := readEdgePages(ctx, ref, 0, 0, true, true,
		func(ol, oo, il, io int) (*EdgePage[*AttributedOut], *EdgePage[*AttributedIn], bool, error) {
			r, err := gen.NodeEdgesAttributedPages(ctx, client, ref, ol, oo, il, io)
			if err != nil {
				return nil, nil, false, err
			}
			if r == nil || r.Node == nil {
				return nil, nil, false, nil
			}
			var out *EdgePage[*AttributedOut]
			var in *EdgePage[*AttributedIn]
			if p := r.Node.OutgoingEdgesPage; p != nil {
				out = &EdgePage[*AttributedOut]{HasMore: p.HasMore}
				for _, e := range p.Items {
					if e == nil {
						return nil, nil, false, errNoPage
					}
					row := &AttributedOut{Type: e.Type, Id: e.Id, Name: e.Name, Loc: e.Loc, IsRunnable: e.IsRunnable, Priority: e.Priority, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt}
					if u := e.CreatedByUser; u != nil {
						row.CreatedByUser = &gen.NodeEdgesAttributedNodeOutgoingEdgesEdgeCreatedByUserNodeRevisionEditor{Handle: u.Handle, Urn: u.Urn}
					}
					if u := e.UpdatedByUser; u != nil {
						row.UpdatedByUser = &gen.NodeEdgesAttributedNodeOutgoingEdgesEdgeUpdatedByUserNodeRevisionEditor{Handle: u.Handle, Urn: u.Urn}
					}
					if t := e.Target; t != nil {
						row.Target = &gen.NodeEdgesAttributedNodeOutgoingEdgesEdgeTargetNode{Id: t.Id, Loc: t.Loc, MemoryId: t.MemoryId}
					}
					out.Items = append(out.Items, row)
				}
			}
			if p := r.Node.IncomingEdgesPage; p != nil {
				in = &EdgePage[*AttributedIn]{HasMore: p.HasMore}
				for _, e := range p.Items {
					if e == nil {
						return nil, nil, false, errNoPage
					}
					row := &AttributedIn{Type: e.Type, Id: e.Id, Name: e.Name, Loc: e.Loc, IsRunnable: e.IsRunnable, Priority: e.Priority, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt}
					if u := e.CreatedByUser; u != nil {
						row.CreatedByUser = &gen.NodeEdgesAttributedNodeIncomingEdgesEdgeCreatedByUserNodeRevisionEditor{Handle: u.Handle, Urn: u.Urn}
					}
					if u := e.UpdatedByUser; u != nil {
						row.UpdatedByUser = &gen.NodeEdgesAttributedNodeIncomingEdgesEdgeUpdatedByUserNodeRevisionEditor{Handle: u.Handle, Urn: u.Urn}
					}
					if s := e.Source; s != nil {
						row.Source = &gen.NodeEdgesAttributedNodeIncomingEdgesEdgeSourceNode{Id: s.Id, Loc: s.Loc, MemoryId: s.MemoryId}
					}
					in.Items = append(in.Items, row)
				}
			}
			return out, in, true, nil
		})
	if err != nil {
		return nil, err
	}
	return &AttributedEdges{Found: found, Outgoing: outRows, Incoming: inRows}, nil
}
