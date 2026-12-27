package team

import (
	"context"
	"fmt"

	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
)

// One command-local capability decision covers the head and every page. Older
// servers never receive an attributed legacy read: that would acknowledge
// before delivery. Recheck the binding before every attributed request.
type chatReadAttribution struct {
	f           *cmdutil.Factory
	session     string
	appID       string
	unsupported bool
	// noMark: this server refused readMark (cli#4490); mark is the last page's verdict.
	noMark bool
	mark   *cmdutil.ReadMark
}

func newChatReadAttribution(ctx context.Context, f *cmdutil.Factory, appRef string, b *binding) *chatReadAttribution {
	a := &chatReadAttribution{f: f}
	if b != nil && b.SessionID != "" && b.Server != "" && bindingServerMatches(f, b) && isBindingsApp(ctx, f, appRef, b.AppID) && bindingIsSession(ctx, b.SessionID) {
		a.session = b.SessionID
		a.appID = b.AppID
	}
	return a
}
func (a *chatReadAttribution) enabled(ctx context.Context) bool {
	if a.session == "" || a.unsupported {
		return false
	}
	current, _, err := readBinding(ctx)
	return err == nil && current != nil && current.SessionID == a.session &&
		current.AppID == a.appID && current.Server != "" && bindingServerMatches(a.f, current)
}
func (a *chatReadAttribution) fallback(err error) bool {
	if !api.IsUnknownGraphQLArgument(err, "advanceReadState", "Query.teamChatMessages") {
		return false
	}
	a.unsupported = true
	fmt.Fprintln(a.f.IOStreams.ErrOut, "note: this server lacks acknowledgement suppression; chat reads are headerless and session attribution is unavailable")
	return true
}
func (a *chatReadAttribution) head(ctx context.Context, client graphql.Client, appRef string) (*gen.TeamChatReadHeadResponse, error) {
	if a.enabled(ctx) {
		r, err := gen.TeamChatReadHeadAttributed(api.WithSession(ctx, a.session), client, appRef)
		if err != nil {
			if !a.fallback(err) {
				return nil, err
			}
		} else {
			out := &gen.TeamChatReadHeadResponse{}
			if r.TeamChatMessages != nil {
				out.TeamChatMessages = &gen.TeamChatReadHeadTeamChatMessagesTeamChatMessagesPage{}
				for _, m := range r.TeamChatMessages.Items {
					if m == nil {
						out.TeamChatMessages.Items = append(out.TeamChatMessages.Items, nil)
					} else {
						out.TeamChatMessages.Items = append(out.TeamChatMessages.Items, &gen.TeamChatReadHeadTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage{Seq: m.Seq})
					}
				}
			}
			return out, nil
		}
	}
	return gen.TeamChatReadHead(ctx, client, appRef)
}

// pageItem is one message of a page in the shape every read path hands on.
type pageItem = gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage

// readPage is what one page document returned, whichever of the four documents
// asked: nil page when the server answered no page (the caller refuses that),
// else the items (a nil item stays nil) and the read-mark verdict if given.
type readPage struct {
	have  bool
	items []*pageItem
	mark  *cmdutil.ReadMark
}

func (p readPage) response() *gen.TeamChatMessagesResponse {
	out := &gen.TeamChatMessagesResponse{}
	if p.have {
		out.TeamChatMessages = &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPage{Items: p.items}
	}
	return out
}

func readPageOf[T any](have bool, items []*T, fields func(*T) gen.TeamChatMessageFields, mark *cmdutil.ReadMark) readPage {
	p := readPage{have: have, mark: mark}
	for _, m := range items {
		if m == nil {
			p.items = append(p.items, nil)
		} else {
			p.items = append(p.items, &pageItem{TeamChatMessageFields: fields(m)})
		}
	}
	return p
}

// page reads one page and records the read-mark verdict the server gave it in
// a.mark (cli#4490): nil when the server gave none, because it is older than
// amalit-server#8458 (the field is refused, the read retries without it, and
// the rest of the command does not ask again).
func (a *chatReadAttribution) page(ctx context.Context, client graphql.Client, appRef string, since *int, mentions *string, size *int, before *int) (*gen.TeamChatMessagesResponse, error) {
	a.mark = nil
	if a.enabled(ctx) {
		sctx := api.WithSession(ctx, a.session)
		var p readPage
		var err error
		if !a.noMark {
			p, err = a.attributedPage(sctx, client, appRef, since, mentions, size, before)
			if err != nil && api.IsReadMarkUnsupported(err) {
				a.noMark = true
			}
		}
		if a.noMark {
			var r *gen.TeamChatReadPageAttributedNoMarkResponse
			if r, err = gen.TeamChatReadPageAttributedNoMark(sctx, client, appRef, since, mentions, size, nil, before); err == nil {
				p = readPage{}
				if r.TeamChatMessages != nil {
					p = readPageOf(true, r.TeamChatMessages.Items, func(m *gen.TeamChatReadPageAttributedNoMarkTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage) gen.TeamChatMessageFields {
						return m.TeamChatMessageFields
					}, nil)
				}
			}
		}
		if err == nil {
			a.mark = p.mark
			return p.response(), nil
		}
		if !a.fallback(err) {
			return nil, err
		}
	}
	if !a.noMark {
		r, err := gen.TeamChatReadPage(ctx, client, appRef, since, mentions, size, nil, before)
		if err == nil {
			p := readPage{}
			if r.TeamChatMessages != nil {
				var mark *cmdutil.ReadMark
				if rm := r.TeamChatMessages.ReadMark; rm != nil {
					mark = cmdutil.ReadMarkOf(rm)
				}
				p = readPageOf(true, r.TeamChatMessages.Items, func(m *gen.TeamChatReadPageTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage) gen.TeamChatMessageFields {
					return m.TeamChatMessageFields
				}, mark)
			}
			a.mark = p.mark
			return p.response(), nil
		}
		if !api.IsReadMarkUnsupported(err) {
			return nil, err
		}
		a.noMark = true
	}
	r, err := gen.TeamChatReadPageNoMark(ctx, client, appRef, since, mentions, size, nil, before)
	if err != nil {
		return nil, err
	}
	p := readPage{}
	if r.TeamChatMessages != nil {
		p = readPageOf(true, r.TeamChatMessages.Items, func(m *gen.TeamChatReadPageNoMarkTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage) gen.TeamChatMessageFields {
			return m.TeamChatMessageFields
		}, nil)
	}
	return p.response(), nil
}

func (a *chatReadAttribution) attributedPage(ctx context.Context, client graphql.Client, appRef string, since *int, mentions *string, size *int, before *int) (readPage, error) {
	r, err := gen.TeamChatReadPageAttributed(ctx, client, appRef, since, mentions, size, nil, before)
	if err != nil || r.TeamChatMessages == nil {
		return readPage{}, err
	}
	var mark *cmdutil.ReadMark
	if rm := r.TeamChatMessages.ReadMark; rm != nil {
		mark = cmdutil.ReadMarkOf(rm)
	}
	return readPageOf(true, r.TeamChatMessages.Items, func(m *gen.TeamChatReadPageAttributedTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage) gen.TeamChatMessageFields {
		return m.TeamChatMessageFields
	}, mark), nil
}

// thread is the --thread read (cli#1262): the direct replies to one seq,
// filtered by the server. Separate operations from page, so an ordinary read
// never carries the new replyToSeq argument to a server that predates it. The
// result is shaped like page's so the caller's loop is shared.
func (a *chatReadAttribution) thread(ctx context.Context, client graphql.Client, appRef string, replyTo int, since *int, mentions *string, size *int, before *int) (*gen.TeamChatMessagesResponse, error) {
	if a.enabled(ctx) {
		r, err := gen.TeamChatThreadAttributed(api.WithSession(ctx, a.session), client, appRef, replyTo, since, mentions, size, before)
		if err != nil {
			if !a.fallback(err) {
				return nil, err
			}
		} else {
			out := &gen.TeamChatMessagesResponse{}
			if r.TeamChatMessages != nil {
				out.TeamChatMessages = &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPage{}
				for _, m := range r.TeamChatMessages.Items {
					if m == nil {
						out.TeamChatMessages.Items = append(out.TeamChatMessages.Items, nil)
					} else {
						out.TeamChatMessages.Items = append(out.TeamChatMessages.Items, &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage{TeamChatMessageFields: m.TeamChatMessageFields})
					}
				}
			}
			return out, nil
		}
	}
	r, err := gen.TeamChatThread(ctx, client, appRef, replyTo, since, mentions, size, before)
	if err != nil {
		return nil, err
	}
	out := &gen.TeamChatMessagesResponse{}
	if r.TeamChatMessages != nil {
		out.TeamChatMessages = &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPage{}
		for _, m := range r.TeamChatMessages.Items {
			if m == nil {
				out.TeamChatMessages.Items = append(out.TeamChatMessages.Items, nil)
			} else {
				out.TeamChatMessages.Items = append(out.TeamChatMessages.Items, &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage{TeamChatMessageFields: m.TeamChatMessageFields})
			}
		}
	}
	return out, nil
}

// tags retains every filter through the only compatibility retry. A failure
// of the tag document itself is returned, never widened to an ordinary read.
func (a *chatReadAttribution) tags(ctx context.Context, client graphql.Client, appRef string, since *int, mentions *string, size *int, before *int, head *string, untagged *bool) (*gen.TeamChatMessagesResponse, error) {
	out := &gen.TeamChatMessagesResponse{}
	if a.enabled(ctx) {
		r, err := gen.TeamChatTagsAttributed(api.WithSession(ctx, a.session), client, appRef, since, mentions, size, before, head, untagged)
		if err != nil {
			if !a.fallback(err) {
				return nil, err
			}
		} else {
			if r.TeamChatMessages != nil {
				out.TeamChatMessages = &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPage{}
				for _, m := range r.TeamChatMessages.Items {
					if m != nil {
						out.TeamChatMessages.Items = append(out.TeamChatMessages.Items, &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage{TeamChatMessageFields: m.TeamChatMessageFields})
					}
				}
			}
			return out, nil
		}
	}
	r, err := gen.TeamChatTags(ctx, client, appRef, since, mentions, size, before, head, untagged)
	if err != nil {
		return nil, err
	}
	if r.TeamChatMessages != nil {
		out.TeamChatMessages = &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPage{}
		for _, m := range r.TeamChatMessages.Items {
			if m != nil {
				out.TeamChatMessages.Items = append(out.TeamChatMessages.Items, &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage{TeamChatMessageFields: m.TeamChatMessageFields})
			}
		}
	}
	return out, nil
}

// Plural reads use their own document so old servers still accept one head.
func (a *chatReadAttribution) tagsMulti(ctx context.Context, client graphql.Client, appRef string, since *int, mentions *string, size *int, before *int, heads []string, untagged *bool) (*gen.TeamChatMessagesResponse, error) {
	out := &gen.TeamChatMessagesResponse{}
	if a.enabled(ctx) {
		r, err := gen.TeamChatTagsMultiAttributed(api.WithSession(ctx, a.session), client, appRef, since, mentions, size, before, heads, untagged)
		if err != nil {
			if !a.fallback(err) {
				return nil, err
			}
		} else {
			if r.TeamChatMessages != nil {
				out.TeamChatMessages = &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPage{}
				for _, m := range r.TeamChatMessages.Items {
					if m != nil {
						out.TeamChatMessages.Items = append(out.TeamChatMessages.Items, &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage{TeamChatMessageFields: m.TeamChatMessageFields})
					}
				}
			}
			return out, nil
		}
	}
	r, err := gen.TeamChatTagsMulti(ctx, client, appRef, since, mentions, size, before, heads, untagged)
	if err != nil {
		return nil, err
	}
	if r.TeamChatMessages != nil {
		out.TeamChatMessages = &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPage{}
		for _, m := range r.TeamChatMessages.Items {
			if m != nil {
				out.TeamChatMessages.Items = append(out.TeamChatMessages.Items, &gen.TeamChatMessagesTeamChatMessagesTeamChatMessagesPageItemsTeamChatMessage{TeamChatMessageFields: m.TeamChatMessageFields})
			}
		}
	}
	return out, nil
}
