package api

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// batchInlineEdges is the first page of each edge direction a nodeBatch carries for every node (cli#4633). The server
// costs a list as its size times its fields, so a full 200-row page under up to 200 nodes would be refused as too
// complex; a small page keeps the batch cheap and a node with more edges is completed by its own tail read.
const batchInlineEdges = 10

type (
	batchOut = gen.NodeBatchNodeBatchNodeBatchResultNodesNodeOutgoingEdgesEdge
	batchIn  = gen.NodeBatchNodeBatchNodeBatchResultNodesNodeIncomingEdgesEdge
)

func outEdgeOf(e gen.BatchOutEdge) *batchOut {
	row := &batchOut{Type: e.Type, Id: e.Id, Name: e.Name, Loc: e.Loc, Description: e.Description, IsRunnable: e.IsRunnable, Priority: e.Priority, Condition: e.Condition, Data: e.Data}
	if t := e.Target; t != nil {
		row.Target = &gen.NodeBatchNodeBatchNodeBatchResultNodesNodeOutgoingEdgesEdgeTargetNode{Id: t.Id, Loc: t.Loc, MemoryId: t.MemoryId}
	}
	return row
}

func inEdgeOf(e gen.BatchInEdge) *batchIn {
	row := &batchIn{Type: e.Type, Id: e.Id, Name: e.Name, Loc: e.Loc, Priority: e.Priority, IsRunnable: e.IsRunnable, Data: e.Data}
	if s := e.Source; s != nil {
		row.Source = &gen.NodeBatchNodeBatchNodeBatchResultNodesNodeIncomingEdgesEdgeSourceNode{Id: s.Id, Loc: s.Loc, MemoryId: s.MemoryId}
	}
	return row
}

// readNodeBatchPaged is NodeBatch through the page fields: the same node projection, each node's edges as first pages
// of batchInlineEdges, and a node with more of either direction completed by readEdgePages from where the page ended
// (cli#4633). The result is the type the old read yields, so no caller changes.
func readNodeBatchPaged(ctx context.Context, client graphql.Client, refs []string, memory, prefix *string) (*gen.NodeBatchResponse, error) {
	resp, err := gen.NodeBatchPaged(ctx, client, batchInlineEdges, refs, memory, prefix)
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.NodeBatch == nil {
		return &gen.NodeBatchResponse{}, nil
	}
	r := resp.NodeBatch
	nodes := make([]*batchNode, 0, len(r.Nodes))
	for _, pn := range r.Nodes {
		if pn == nil {
			nodes = append(nodes, nil)
			continue
		}
		raw, err := json.Marshal(pn)
		if err != nil {
			return nil, err
		}
		n := &batchNode{}
		if err := json.Unmarshal(raw, n); err != nil {
			return nil, err
		}
		n.OutgoingEdges = []*batchOut{}
		n.IncomingEdges = []*batchIn{}
		moreOut, moreIn := false, false
		if p := pn.OutgoingEdgesPage; p != nil {
			moreOut = p.HasMore
			for _, e := range p.Items {
				if e == nil {
					return nil, errNoPage
				}
				n.OutgoingEdges = append(n.OutgoingEdges, outEdgeOf(e.BatchOutEdge))
			}
		} else {
			return nil, errNoPage
		}
		if p := pn.IncomingEdgesPage; p != nil {
			moreIn = p.HasMore
			for _, e := range p.Items {
				if e == nil {
					return nil, errNoPage
				}
				n.IncomingEdges = append(n.IncomingEdges, inEdgeOf(e.BatchInEdge))
			}
		} else {
			return nil, errNoPage
		}
		if moreOut || moreIn {
			outRows, inRows, found, err := readEdgePages(ctx, n.Id, len(n.OutgoingEdges), len(n.IncomingEdges), moreOut, moreIn,
				func(ol, oo, il, io int) (*EdgePage[*batchOut], *EdgePage[*batchIn], bool, error) {
					t, err := gen.NodeBatchEdgesTail(ctx, client, n.Id, ol, oo, il, io)
					if err != nil {
						return nil, nil, false, err
					}
					if t == nil || t.Node == nil {
						return nil, nil, false, nil
					}
					var out *EdgePage[*batchOut]
					var in *EdgePage[*batchIn]
					if p := t.Node.OutgoingEdgesPage; p != nil {
						out = &EdgePage[*batchOut]{HasMore: p.HasMore}
						for _, e := range p.Items {
							if e == nil {
								return nil, nil, false, errNoPage
							}
							out.Items = append(out.Items, outEdgeOf(e.BatchOutEdge))
						}
					}
					if p := t.Node.IncomingEdgesPage; p != nil {
						in = &EdgePage[*batchIn]{HasMore: p.HasMore}
						for _, e := range p.Items {
							if e == nil {
								return nil, nil, false, errNoPage
							}
							in.Items = append(in.Items, inEdgeOf(e.BatchInEdge))
						}
					}
					return out, in, true, nil
				})
			if err != nil {
				return nil, err
			}
			if !found {
				return nil, fmt.Errorf("the node %s listed in the batch could not be read again for its remaining edges", n.Id)
			}
			n.OutgoingEdges = append(n.OutgoingEdges, outRows...)
			n.IncomingEdges = append(n.IncomingEdges, inRows...)
		}
		nodes = append(nodes, n)
	}
	return &gen.NodeBatchResponse{NodeBatch: &gen.NodeBatchNodeBatchNodeBatchResult{Nodes: nodes, Truncated: r.Truncated, Omitted: r.Omitted, Unavailable: r.Unavailable}}, nil
}
