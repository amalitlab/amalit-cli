package api

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/Khan/genqlient/graphql"

	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/api/gqltypes"
)

// ListNode is the shallow node projection the unified `findNodes` field returns
// under hits[].node — id/loc/name/type/tags/seq/isRunnable/updatedAt.
// Canonical urn and nullable inheritedFrom preserve server-authorized provenance
// (cli#1708); they never cause a separate base-memory read. Aliased
// here so callers don't spell the deeply-nested genqlient type name (and so a
// future projection change is a one-line edit), matching the batchNode alias
// pattern in nodedoc.go.
//
// Properties and Data are the two JSONB columns, and they are OPT-IN (#602):
// they arrive only when FindNodesProjected was asked for them, and are nil
// otherwise. A nil here therefore means "not requested", NEVER "the node has
// none" — the two are indistinguishable at this type, which is the whole defect
// #602 was filed for. Read them only on the path that asked for them.
type ListNode = gen.FindNodesWithCommentSummaryFindNodesFindNodesResultHitsNodeHitNode

// FindNodesPage is the flattened result of one findNodes call: the hit nodes
// (hits[].node hoisted to a bare slice, the shape every old `nodes`/`nodeSearch`
// caller expects), plus the envelope's total and the degraded/reason notes that
// `spec find` surfaces on a vector-less memory. Nodes is always non-nil.
type FindNodesPage struct {
	Nodes []*ListNode
	Total *int
	// HasMore is the envelope's hasMore (cor:api:120:04): true or false where the server says, nil where it does not
	// (a vector or hybrid search, minScore, an older server). Nil NEVER means "no more rows" (cli#4107).
	HasMore  *bool
	Degraded *string
	Reason   *string
}

// FindNodes runs the unified node search/list (cor:api:090) and flattens the
// hits[].node envelope into a bare node slice. Omit query for a filtered list
// in deterministic order (the old `nodes` semantics); pass query + mode to rank
// (the old `nodeSearch`). sortProperty orders by a properties/data JSON path and
// overrides sort when set (#719). All args are optional; nil pointers are omitted
// from the wire so the server applies no constraint. The caller maps GraphQL
// errors through MapError as usual.
func FindNodes(
	ctx context.Context,
	client graphql.Client,
	query *string,
	mode *gen.FindNodesMode,
	filter *gen.NodeFilter,
	sort *gen.NodeSort,
	sortProperty *gqltypes.NodePropertySort,
	limit, offset *int,
) (*FindNodesPage, error) {
	return FindNodesProjected(ctx, client, query, mode, filter, sort, sortProperty, limit, offset, false, false)
}

// FindNodesProjected is FindNodes with the two JSONB columns opt-in (#602).
// Pass withProperties / withData to select `properties` / `data` on the hit
// nodes; each is independent, so a caller that wants only the data envelope
// does not pay for properties. Every other caller should use FindNodes, whose
// projection is deliberately thin — a listing is an index.
//
// The columns are separate arguments rather than one flag because they are
// separate payloads: this is the read half of `--where`'s `field` key, which
// names exactly these two columns, and the symmetry is the point (#602).
func FindNodesProjected(
	ctx context.Context,
	client graphql.Client,
	query *string,
	mode *gen.FindNodesMode,
	filter *gen.NodeFilter,
	sort *gen.NodeSort,
	sortProperty *gqltypes.NodePropertySort,
	limit, offset *int,
	withProperties, withData bool,
) (*FindNodesPage, error) {
	resp, err := FindNodesRaw(ctx, client, query, mode, filter, sort, sortProperty, limit, offset, withProperties, withData)
	if err != nil {
		return nil, err
	}
	page := &FindNodesPage{Nodes: []*ListNode{}}
	if r := resp.FindNodes; r != nil {
		page.Total = r.Total
		page.HasMore = r.HasMore
		page.Degraded = r.Degraded
		page.Reason = r.Reason
		for _, h := range r.Hits {
			if h == nil || h.Node == nil {
				continue
			}
			page.Nodes = append(page.Nodes, ListNodeFromProjection(h.Node))
		}
	}
	return page, nil
}

// FindNodesCommentSummaryProjected uses a distinct opt-in document so the
// ordinary query does not name provider-new fields, even behind @include.
// There is no unfiltered fallback when a provider cannot answer this document.
func FindNodesCommentSummaryProjected(
	ctx context.Context, client graphql.Client, query *string, mode *gen.FindNodesMode,
	filter *gen.NodeFilter, sort *gen.NodeSort, sortProperty *gqltypes.NodePropertySort,
	limit, offset *int, withProperties, withData bool,
) (*FindNodesPage, error) {
	resp, err := gen.FindNodesWithCommentSummary(ctx, client, query, mode, filter, sort, sortProperty, limit, offset, withProperties, withData)
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.FindNodes == nil {
		return nil, fmt.Errorf("server returned no comment-summary listing")
	}
	r := resp.FindNodes
	// A null or absent hits list is an incomplete answer, not an empty page;
	// only an explicit [] is empty.
	if r.Hits == nil {
		return nil, fmt.Errorf("server returned no hits list in comment-summary listing")
	}
	page := &FindNodesPage{Nodes: []*ListNode{}, Total: r.Total, Degraded: r.Degraded, Reason: r.Reason}
	for _, h := range r.Hits {
		if h == nil || h.Node == nil {
			return nil, fmt.Errorf("server returned a missing node in comment-summary listing")
		}
		page.Nodes = append(page.Nodes, h.Node)
	}
	return page, nil
}

// ListNodeFromProjection preserves the legacy projection for callers that do
// not opt into feedback. In particular it invents no comment summary.
func ListNodeFromProjection(n *gen.FindNodesFindNodesFindNodesResultHitsNodeHitNode) *ListNode {
	if n == nil {
		return nil
	}
	row := &ListNode{Id: n.Id, Urn: n.Urn, MemoryId: n.MemoryId, Loc: n.Loc, Name: n.Name, NodeType: n.NodeType, Tags: n.Tags, Seq: n.Seq, IsRunnable: n.IsRunnable, Role: n.Role, UpdatedAt: n.UpdatedAt, Properties: n.Properties, Data: n.Data}
	if n.InheritedFrom != nil {
		row.InheritedFrom = &gen.FindNodesWithCommentSummaryFindNodesFindNodesResultHitsNodeHitNodeInheritedFrom{AgentId: n.InheritedFrom.AgentId, AgentUrn: n.InheritedFrom.AgentUrn}
	}
	return row
}

// FindNodesRaw is gen.FindNodes with the older-server fallback for `hasMore` (cli#4107): a server before
// hadron-server#7166 rejects the field, and the CLI must still list against it. Every caller of the FindNodes
// document goes through here, so none is refused by an older server. HasMore is nil in the answer of such a server.
func FindNodesRaw(
	ctx context.Context,
	client graphql.Client,
	query *string,
	mode *gen.FindNodesMode,
	filter *gen.NodeFilter,
	sort *gen.NodeSort,
	sortProperty *gqltypes.NodePropertySort,
	limit, offset *int,
	withProperties, withData bool,
) (*gen.FindNodesResponse, error) {
	return gen.FindNodes(ctx, hasMoreFallbackClient{client}, query, mode, filter, sort, sortProperty, limit, offset, withProperties, withData)
}

// hasMoreRefused remembers the clients whose server rejected `hasMore`, so a drain of many pages pays the refused
// request once. Only a pointer client is remembered (see memoKey); any other is retried per request.
var hasMoreRefused sync.Map

// hasMoreFallbackClient retries only the framework's exact missing-field refusal of `hasMore`, with the generated
// document minus that one selection (its operation, variables and other selections stay identical).
type hasMoreFallbackClient struct{ graphql.Client }

// memoKey is the client as a memo key: only a non-nil pointer client is remembered (every production client is one), so a
// nil, struct or otherwise unhashable client is retried per request and never panics the map.
func (c hasMoreFallbackClient) memoKey() (any, bool) {
	v := reflect.ValueOf(c.Client)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return nil, false
	}
	return c.Client, true
}

func (c hasMoreFallbackClient) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	const field = "\n\t\thasMore"
	key, memo := c.memoKey()
	if memo {
		if _, old := hasMoreRefused.Load(key); old && strings.Count(req.Query, field) == 1 {
			return c.retryWithout(ctx, req, resp, field)
		}
	}
	observedCtx, shape := WithGraphQLErrorShape(ctx)
	err := c.Client.MakeRequest(observedCtx, req, resp)
	if err == nil || shape.HadNullEntry() || !IsFrameworkValidationOnlyFor(err, "hasMore") {
		return err
	}
	// A spec-conforming server raises a validation error before execution and returns no data; a response that
	// carries a listing beside the refusal is one we cannot vouch for (cli#3529).
	if d, ok := resp.Data.(*gen.FindNodesResponse); ok && d != nil && d.FindNodes != nil {
		return err
	}
	if strings.Count(req.Query, field) != 1 {
		return err
	}
	if retryErr := c.retryWithout(ctx, req, resp, field); retryErr != nil {
		return retryErr
	}
	if memo {
		hasMoreRefused.Store(key, struct{}{})
	}
	return nil
}

func (c hasMoreFallbackClient) retryWithout(ctx context.Context, req *graphql.Request, resp *graphql.Response, field string) error {
	legacy := *req
	legacy.Query = strings.Replace(req.Query, field, "", 1)
	// A failed request may have populated partial data; never reuse it on retry.
	data := &gen.FindNodesResponse{}
	if err := c.Client.MakeRequest(ctx, &legacy, &graphql.Response{Data: data}); err != nil {
		return err
	}
	*resp.Data.(*gen.FindNodesResponse) = *data
	return nil
}
