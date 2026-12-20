package team

import (
	"context"
	"fmt"
	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
)

// Keep the unfiltered document for old servers. Explicit filters never retry
// without the filter: an apparently complete but wider answer is incorrect.
//
// With a sort (cli#4126, --sort) the request is the separate sorted document, so
// a server that predates `sort` refuses it as the unknown argument it is; no
// sort sends the documents below unchanged.
func sessionPage1337(ctx context.Context, client graphql.Client, repo, worker, customer, typ *string, limit, offset *int, sort []*gen.SessionSortInput) (*gen.TeamSessionsPageResponse, error) {
	if len(sort) > 0 {
		r, err := gen.TeamSessionsPageSorted(ctx, client, customer, typ, repo, worker, limit, offset, sort)
		if err != nil {
			return nil, err
		}
		if r == nil || r.SessionsPage == nil {
			return nil, fmt.Errorf("server returned no sessions page")
		}
		p := &gen.TeamSessionsPageSessionsPageSessionPage{Total: r.SessionsPage.Total, HasMore: r.SessionsPage.HasMore, Items: []*gen.TeamSessionsPageSessionsPageSessionPageItemsSession{}}
		for _, s := range r.SessionsPage.Items {
			if s != nil {
				p.Items = append(p.Items, &gen.TeamSessionsPageSessionsPageSessionPageItemsSession{TeamSessionFields: s.TeamSessionFields})
			}
		}
		return &gen.TeamSessionsPageResponse{SessionsPage: p}, nil
	}
	if customer == nil && typ == nil {
		return gen.TeamSessionsPage(ctx, client, repo, worker, limit, offset)
	}
	r, err := gen.TeamSessionsPageFiltered(ctx, client, repo, customer, typ, worker, limit, offset)
	if err != nil {
		return nil, err
	}
	if r == nil || r.SessionsPage == nil {
		return nil, fmt.Errorf("server returned no sessions page")
	}
	p := &gen.TeamSessionsPageSessionsPageSessionPage{Total: r.SessionsPage.Total, HasMore: r.SessionsPage.HasMore, Items: []*gen.TeamSessionsPageSessionsPageSessionPageItemsSession{}}
	for _, s := range r.SessionsPage.Items {
		if s != nil {
			p.Items = append(p.Items, &gen.TeamSessionsPageSessionsPageSessionPageItemsSession{TeamSessionFields: s.TeamSessionFields})
		}
	}
	return &gen.TeamSessionsPageResponse{SessionsPage: p}, nil
}

// sessionSortInputs turns parsed --sort keys into the generated input; the
// fields come from the generated enum (cmdutil.ParseSortFlag checked them).
func sessionSortInputs(keys []cmdutil.SortKey) []*gen.SessionSortInput {
	var out []*gen.SessionSortInput
	for _, k := range keys {
		out = append(out, &gen.SessionSortInput{Field: gen.SessionSortField(k.Field), Direction: k.Direction})
	}
	return out
}

func sessionSortFields() []string {
	out := make([]string, 0, len(gen.AllSessionSortField))
	for _, f := range gen.AllSessionSortField {
		out = append(out, string(f))
	}
	return out
}
