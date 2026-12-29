package comment

import (
	"context"
	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

type graphqlService struct{ client graphql.Client }

func ConnectGraphQL(f *cmdutil.Factory) Connect {
	return func(context.Context) (Service, error) {
		client, err := f.GraphQLClient()
		if err != nil {
			return nil, err
		}
		return &graphqlService{client: client}, nil
	}
}

// errDeleteThreadOutcomeUnknown is the exit-1 answer for a delete-thread whose
// result is absent: the write was sent, so it may have applied (#2538, #2547).
func errDeleteThreadOutcomeUnknown() error {
	return exitcode.Newf(exitcode.Error, "server returned no delete-thread result; outcome unknown, read the thread (comment get) before retrying")
}
func missingResult() error {
	return exitcode.Newf(exitcode.Unavailable, "comment operation returned no result; outcome is unknown — read before retrying a write")
}
func (s *graphqlService) List(ctx context.Context, ref string, states []string, limit, offset int) (Page, error) {
	filter := make([]gen.CommentThreadState, len(states))
	for i, state := range states {
		filter[i] = gen.CommentThreadState(state)
	}
	// cli#4633: a thread's replies are read through repliesPage, to the last
	// reply; a server without the page field serves the old field's first 200.
	paged, err := api.PageFieldsSupported(ctx, s.client)
	if err != nil {
		return Page{}, api.MapError(err)
	}
	if paged {
		return s.listPaged(ctx, ref, filter, limit, offset)
	}
	r, err := gen.CommentThreads(ctx, s.client, ref, filter, limit, offset)
	if err != nil {
		return Page{}, api.MapError(err)
	}
	if r == nil || r.CommentThreads == nil {
		return Page{}, missingResult()
	}
	page := Page{Items: []Thread{}, Total: r.CommentThreads.Total}
	for _, item := range r.CommentThreads.Items {
		if item == nil || item.Root == nil {
			return Page{}, missingResult()
		}
		thread := Thread{Root: fromFields(item.Root.CommentFields), Replies: []Comment{}, ReplyCount: item.ReplyCount}
		for _, reply := range item.Replies {
			if reply == nil {
				return Page{}, missingResult()
			}
			thread.Replies = append(thread.Replies, fromFields(reply.CommentFields))
		}
		page.Items = append(page.Items, thread)
	}
	return page, nil
}

// firstReplyPage is the replies asked of every thread in the thread list. The server's admission cost multiplies the
// list's size by each thread's reply page (replies x CommentFields), so a full 200-reply page under a list of threads
// is refused QUERY_TOO_COMPLEX (cli#4633, QA F2). A small first page keeps the list cheap; a thread with more replies is
// then read alone, at the full page size.
const firstReplyPage = 20

// listPaged reads each listed thread's replies to the end: the first page rides
// the thread list, the rest come from the thread at the same position of the
// same filter (the only door to one thread's replies is commentThreads).
func (s *graphqlService) listPaged(ctx context.Context, ref string, filter []gen.CommentThreadState, limit, offset int) (Page, error) {
	r, err := gen.CommentThreadsPaged(ctx, s.client, ref, filter, limit, offset, firstReplyPage)
	if err != nil {
		return Page{}, api.MapError(err)
	}
	if r == nil || r.CommentThreads == nil {
		return Page{}, missingResult()
	}
	page := Page{Items: []Thread{}, Total: r.CommentThreads.Total}
	for i, item := range r.CommentThreads.Items {
		if item == nil || item.Root == nil || item.RepliesPage == nil {
			return Page{}, missingResult()
		}
		thread := Thread{Root: fromFields(item.Root.CommentFields), Replies: []Comment{}, ReplyCount: item.ReplyCount}
		for _, reply := range item.RepliesPage.Items {
			if reply == nil {
				return Page{}, missingResult()
			}
			thread.Replies = append(thread.Replies, fromFields(reply.CommentFields))
		}
		if item.RepliesPage.HasMore {
			rootID := item.Root.Id
			first := len(thread.Replies)
			more, err := api.ReadAllPages(ctx, "replies of thread "+rootID, func(from int) ([]Comment, bool, error) {
				return s.replyTail(ctx, ref, filter, offset+i, rootID, first+from)
			})
			if err != nil {
				return Page{}, api.MapError(err)
			}
			thread.Replies = append(thread.Replies, more...)
		}
		page.Items = append(page.Items, thread)
	}
	return page, nil
}

func (s *graphqlService) replyTail(ctx context.Context, ref string, filter []gen.CommentThreadState, threadOffset int, rootID string, replyOffset int) ([]Comment, bool, error) {
	r, err := gen.CommentThreadRepliesPage(ctx, s.client, ref, filter, threadOffset, api.PageSize, replyOffset)
	if err != nil {
		return nil, false, err
	}
	if r == nil || r.CommentThreads == nil || len(r.CommentThreads.Items) != 1 || r.CommentThreads.Items[0] == nil || r.CommentThreads.Items[0].Root == nil || r.CommentThreads.Items[0].RepliesPage == nil {
		return nil, false, missingResult()
	}
	item := r.CommentThreads.Items[0]
	if item.Root.Id != rootID {
		// The thread list moved between the two reads (a thread opened, resolved or deleted).
		return nil, false, exitcode.Newf(exitcode.Conflict, "the thread list changed while its replies were being read; no complete list was read, run the command again")
	}
	out := make([]Comment, 0, len(item.RepliesPage.Items))
	for _, reply := range item.RepliesPage.Items {
		if reply == nil {
			return nil, false, missingResult()
		}
		out = append(out, fromFields(reply.CommentFields))
	}
	return out, item.RepliesPage.HasMore, nil
}
func (s *graphqlService) Get(ctx context.Context, ref string) (*Comment, error) {
	r, err := gen.GetComment(ctx, s.client, ref)
	if err != nil {
		return nil, api.MapError(err)
	}
	if r == nil {
		return nil, missingResult()
	}
	if r.Comment == nil {
		return nil, nil
	}
	c := fromFields(r.Comment.CommentFields)
	return &c, nil
}
func (s *graphqlService) Create(ctx context.Context, ref, body string, quote *string, anchor *int) (Comment, error) {
	r, err := gen.CreateComment(ctx, s.client, ref, body, quote, anchor)
	if err != nil {
		return Comment{}, api.MapError(err)
	}
	if r == nil || r.CreateComment == nil {
		return Comment{}, missingResult()
	}
	return fromFields(r.CreateComment.CommentFields), nil
}
func (s *graphqlService) Reply(ctx context.Context, ref, body string) (Comment, error) {
	r, err := gen.ReplyToComment(ctx, s.client, ref, body)
	if err != nil {
		return Comment{}, api.MapError(err)
	}
	if r == nil || r.ReplyToComment == nil {
		return Comment{}, missingResult()
	}
	return fromFields(r.ReplyToComment.CommentFields), nil
}
func (s *graphqlService) Edit(ctx context.Context, ref string, body, quote *string, expected int) (Comment, error) {
	r, err := gen.EditComment(ctx, s.client, ref, body, quote, expected)
	if err != nil {
		return Comment{}, api.MapError(err)
	}
	if r == nil || r.EditComment == nil {
		return Comment{}, missingResult()
	}
	return fromFields(r.EditComment.CommentFields), nil
}
func (s *graphqlService) Delete(ctx context.Context, ref string, expected int) (Comment, error) {
	r, err := gen.DeleteComment(ctx, s.client, ref, expected)
	if err != nil {
		return Comment{}, api.MapError(err)
	}
	if r == nil || r.DeleteComment == nil {
		return Comment{}, missingResult()
	}
	return fromFields(r.DeleteComment.CommentFields), nil
}
func (s *graphqlService) DeleteThread(ctx context.Context, ref, reason string) (*bool, error) {
	r, err := gen.DeleteCommentThread(ctx, s.client, ref, reason)
	if err != nil {
		return nil, api.MapError(err)
	}
	if r == nil || r.DeleteCommentThread == nil {
		// The mutation was sent, so whether it executed is unknown — a blind
		// retry is the one thing this error must prevent (#2538, the #2493
		// pattern; exit 7 is the transport class and would say retry is safe).
		return nil, errDeleteThreadOutcomeUnknown()
	}
	return r.DeleteCommentThread, nil
}
func (s *graphqlService) Resolve(ctx context.Context, ref string, expected int, reopen bool) (Comment, error) {
	if reopen {
		r, err := gen.ReopenCommentThread(ctx, s.client, ref, expected)
		if err != nil {
			return Comment{}, api.MapError(err)
		}
		if r == nil || r.ReopenCommentThread == nil {
			return Comment{}, missingResult()
		}
		return fromFields(r.ReopenCommentThread.CommentFields), nil
	}
	r, err := gen.ResolveCommentThread(ctx, s.client, ref, expected)
	if err != nil {
		return Comment{}, api.MapError(err)
	}
	if r == nil || r.ResolveCommentThread == nil {
		return Comment{}, missingResult()
	}
	return fromFields(r.ResolveCommentThread.CommentFields), nil
}
func actor(a gen.CommentActorFields) *Actor {
	return &Actor{ID: a.Id, Name: a.Name, Handle: a.Handle, URN: a.Urn}
}
func fromFields(c gen.CommentFields) Comment {
	out := Comment{ID: c.Id, URN: c.Urn, PortalURL: c.PortalUrl, ThreadRootID: c.ThreadRootId, IsTopLevel: c.IsTopLevel, AnchorRevision: c.AnchorRevision, AnchorIsCurrent: c.AnchorIsCurrent, Quote: c.Quote, Body: c.Body, Deleted: c.Deleted, DeletedAt: c.DeletedAt, EditedAt: c.EditedAt, ResolvedAt: c.ResolvedAt, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, RevSeq: c.RevSeq}
	// Preserve absence: encrypted targets have no content fingerprint.
	out.AnchorApprovalHash = c.AnchorApprovalHash
	if c.State != nil {
		state := string(*c.State)
		out.State = &state
	}
	if c.Target != nil {
		out.Target = Target{ID: c.Target.Id, URN: c.Target.Urn, Name: c.Target.Name, NodeType: c.Target.NodeType, Revision: c.Target.RevSeq}
	}
	if c.Author != nil {
		out.Author.Kind = string(c.Author.Kind)
		if c.Author.Worker != nil {
			out.Author.Worker = actor(c.Author.Worker.CommentActorFields)
		}
		if c.Author.User != nil {
			out.Author.User = actor(c.Author.User.CommentActorFields)
		}
		if c.Author.Agent != nil {
			out.Author.Agent = actor(c.Author.Agent.CommentActorFields)
		}
		if c.Author.App != nil {
			out.Author.App = actor(c.Author.App.CommentActorFields)
		}
	}
	if c.ProvenanceUser != nil {
		out.ProvenanceUser = actor(c.ProvenanceUser.CommentActorFields)
	}
	if c.DeletedBy != nil {
		out.DeletedBy = actor(c.DeletedBy.CommentActorFields)
	}
	if c.EditedBy != nil {
		out.EditedBy = actor(c.EditedBy.CommentActorFields)
	}
	if c.ResolvedBy != nil {
		out.ResolvedBy = actor(c.ResolvedBy.CommentActorFields)
	}
	return out
}
