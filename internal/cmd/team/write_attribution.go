package team

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
)

// AuthoredWriteContext is command-local, never a default session on the
// transport. Snapshot before the first lookup, then verify the binding again
// for every authored mutation, and for the one read that predicts such a
// mutation (cli#4310). Other requests retain their existing context.
func AuthoredWriteContext(f *cmdutil.Factory) func(context.Context, *graphql.Request) context.Context {
	var first sync.Once
	var diagnostic sync.Once
	var initial *binding
	var initialErr error
	note := func(subject string, err error) {
		diagnostic.Do(func() {
			fmt.Fprintf(f.IOStreams.ErrOut, "note: worker attribution unavailable (%v); this %s carries no worktree session\n", err, subject)
		})
	}
	// The no-worktree case has its own line (cli#1855): the cwd is not a git
	// worktree at all, so the write is sent as the signed-in person. A note,
	// never a refusal; it does not say the write failed.
	noWorktreeNote := func(subject string, err error) {
		diagnostic.Do(func() {
			fmt.Fprintf(f.IOStreams.ErrOut, "note: no worktree session bound; this team %s is being sent as you (%v)\n", subject, err)
		})
	}
	return func(ctx context.Context, req *graphql.Request) context.Context {
		first.Do(func() { initial, _, initialErr = readBindingFile(ctx) })
		preview := matchPreviewRequest(req)
		// asPerson wins over every door, the App-less ones included: a command that marks its calls as the person's
		// sends no worker session even on a passkey door (cli#4258). None of the five doors has an --as-person flag
		// today; one that gained it would send as the person, and the server would stage the request for the holder.
		if (!preview && !authoredWriteRequest(req)) || asPerson(ctx) {
			return ctx
		}
		subject := "write"
		if preview {
			subject = "dry run"
		}
		appLess := appLessWriteRequest(req)
		if initialErr != nil {
			// errNoWorktree used to be silent (cli#1855), so a refusal
			// downstream named the wrong cause. Note only: person-mode writes
			// from any cwd are legitimate.
			if errors.Is(initialErr, errNoWorktree) {
				// cli#4212: the passkey doors are no team writes (the base printed
				// nothing outside a worktree), so they stay silent there.
				if !appLess {
					noWorktreeNote(subject, initialErr)
				}
			} else {
				note(subject, initialErr)
			}
			return ctx
		}
		if initial == nil || initial.SessionID == "" || initial.WorkerID == "" || initial.AppID == "" || initial.Server == "" {
			return ctx
		}
		current, _, err := readBindingFile(ctx)
		if err != nil {
			note(subject, err)
			return ctx
		}
		if current == nil || current.SessionID != initial.SessionID || current.WorkerID != initial.WorkerID || current.AppID != initial.AppID || current.Server != initial.Server {
			return ctx
		}
		server, err := f.Server()
		if err != nil {
			note(subject, err)
			return ctx
		}
		if server == "" || server != current.Server {
			return ctx
		}
		// cli#4212: the passkey doors belong to no App, so an App context
		// (--app naming another App) has no bearing on them: the binding's
		// session rides regardless, or that holder still gets a staged request.
		app := ""
		if !appLess {
			var err error
			app, err = f.App()
			if err != nil {
				note(subject, err)
				return ctx
			}
		}
		if app != "" {
			same, err := bindingsAppIdentity(ctx, f, app, current.AppID)
			if err != nil {
				note(subject, err)
				return ctx
			}
			if !same {
				return ctx
			}
			// The ambiguous App lookup is a round trip: never use the pre-lookup
			// snapshot if that lookup raced a rebind.
			fresh, _, err := readBindingFile(ctx)
			if err != nil {
				note(subject, err)
				return ctx
			}
			if !sameWriteBinding(fresh, current) {
				return ctx
			}
		}
		// The write goes out through the binding: the #914 notice, once.
		noteEndedBinding(ctx, current)
		// The notice can be a round trip, and a rebind may land during it
		// (Xavier, #915 local P2): the same re-read as after the App lookup
		// above, raw so it never triggers another notice and holds no lock.
		// A changed or unreadable binding attaches nothing.
		after, _, err := readBindingFile(ctx)
		if err != nil {
			note(subject, err)
			return ctx
		}
		if !sameWriteBinding(after, current) {
			return ctx
		}
		return api.WithSession(ctx, current.SessionID)
	}
}

type asPersonKey struct{}

// withAsPerson marks a command's calls as the person's even in a bound
// worktree: no authored write made under ctx carries the worker session. For a
// write the server lets either party make with different rules, where the
// caller must say which (`team host issue --as-person`, #871).
func withAsPerson(ctx context.Context) context.Context {
	return context.WithValue(ctx, asPersonKey{}, true)
}

func asPerson(ctx context.Context) bool {
	v, _ := ctx.Value(asPersonKey{}).(bool)
	return v
}

// matchPreviewOp is the operation name of the dry run's read (queries/*.graphql).
const matchPreviewOp = "AgentTaskMatchPreview"

// matchPreviewRequest reports `task create --dry-run`'s read (cli#4310). The server
// judges it as the create it predicts, parent ownership included, so it takes that
// create's session. The operation name only avoids parsing every other read; the
// selected fields decide.
func matchPreviewRequest(req *graphql.Request) bool {
	if req == nil || req.OpName != matchPreviewOp {
		return false
	}
	doc, err := parseQuery(&ast.Source{Input: req.Query})
	if err != nil {
		return false
	}
	op := doc.Operations.ForName(req.OpName)
	if op == nil || op.Operation != ast.Query || len(op.SelectionSet) == 0 {
		return false
	}
	for _, selection := range op.SelectionSet {
		if f, ok := selection.(*ast.Field); !ok || f.Name != "previewAgentTaskMatch" {
			return false
		}
	}
	return true
}

// parseQuery parses a request's document for the write guards. A seam so a test
// can count parses (cli#3135).
var parseQuery = parser.ParseQuery

// SetQueryParser wraps the guards' query parser for a test. Tests only, and never
// in a parallel test: it is package state.
func SetQueryParser(wrap func(func(*ast.Source) (*ast.QueryDocument, error)) func(*ast.Source) (*ast.QueryDocument, error)) (restore func()) {
	prev := parseQuery
	parseQuery = wrap(prev)
	return func() { parseQuery = prev }
}

// Inspect the selected mutation structurally, not its operation label or
// arbitrary input text. #1606's published fields support #807 regardless of
// its generated operation names. Every root field must be authored; mixed
// maintenance requests and unresolved/cyclic fragments fail closed.
func authoredWriteRequest(req *graphql.Request) bool {
	doc, mutation := parseMutation(req)
	return mutation != nil && authoredMutation(doc, mutation)
}

// parseMutation parses the request once and returns the mutation it selects,
// or nil when it selects none (a read, or a document that does not parse).
func parseMutation(req *graphql.Request) (*ast.QueryDocument, *ast.OperationDefinition) {
	if req == nil {
		return nil, nil
	}
	doc, err := parseQuery(&ast.Source{Input: req.Query})
	if err != nil {
		return nil, nil
	}
	op := doc.Operations.ForName(req.OpName)
	if op == nil && req.OpName == "" && len(doc.Operations) == 1 {
		op = doc.Operations[0]
	}
	if op == nil || op.Operation != ast.Mutation {
		return nil, nil
	}
	return doc, op
}

// appLessWriteRequest reports a request whose every root field is an App-less
// passkey door (cli#4212): a person's own account or organisation act.
func appLessWriteRequest(req *graphql.Request) bool {
	_, mutation := parseMutation(req)
	if mutation == nil || len(mutation.SelectionSet) == 0 {
		return false
	}
	for _, selection := range mutation.SelectionSet {
		f, ok := selection.(*ast.Field)
		if !ok || !appLessWriteField(f.Name) {
			return false
		}
	}
	return true
}

// appLessWriteField names the passkey-confirmed doors, the one list of them. cli#4212 (QTL, Holger 2026-12-21: "the
// session is carried on those doors, a worker session is refused UNAVAILABLE exit 8"): the server answers a worker
// session PASSKEY_CONFIRMATION_UNAVAILABLE / WORKER_SESSION and stages nothing; without the session it saw the holder and
// staged a request for them. A call that is no passkey act (a READER role, say) is judged as the holder either way
// (hadron-server requireOrgRole reads ctx.userId, which a worker session leaves as the holder). Outside a worktree
// nothing changes, and no note is printed (they are no team writes). authoredWriteField includes these names.
func appLessWriteField(field string) bool {
	switch field {
	case "createUserApiKey", "deleteUser", "addOrgMember", "updateOrgMember", "createUserInvitation":
		return true
	}
	return false
}

func authoredMutation(doc *ast.QueryDocument, mutation *ast.OperationDefinition) bool {
	return authoredSelections(doc, mutation.SelectionSet, map[string]bool{})
}

func authoredSelections(doc *ast.QueryDocument, selections ast.SelectionSet, visiting map[string]bool) bool {
	if len(selections) == 0 {
		return false
	}
	for _, selection := range selections {
		switch s := selection.(type) {
		case *ast.Field:
			if !authoredWriteField(s.Name) {
				return false
			}
		case *ast.InlineFragment:
			if s.TypeCondition != "" && s.TypeCondition != "Mutation" {
				return false
			}
			if !authoredSelections(doc, s.SelectionSet, visiting) {
				return false
			}
		case *ast.FragmentSpread:
			f := doc.Fragments.ForName(s.Name)
			if f == nil || f.TypeCondition != "Mutation" || visiting[s.Name] {
				return false
			}
			visiting[s.Name] = true
			ok := authoredSelections(doc, f.SelectionSet, visiting)
			delete(visiting, s.Name)
			if !ok {
				return false
			}
		default:
			return false
		}
	}
	return true
}
func authoredWriteField(field string) bool {
	switch field {
	case "createNode", "createSpecNode", "createTaskNode", "createReviewNode",
		"updateNode", "updateSpecNode", "updateTaskNode", "updateReviewNode",
		"deleteNode", "importNode", "moveNode", "cloneNode", "mergeNodes", "updateNodeData",
		// cli#3749: these take the authoredWith claim as well, and the server asks
		// only a worker session for one.
		"updateNodeProperties", "retireSpec",
		// cli#4134: UpdateNodesInput gained authoredWith (the batch door of node update-batch).
		"updateNodes",
		"createEdge", "updateEdge", "deleteEdge", "searchReplaceInNodes", "searchReplaceInSpecNodes",
		"createObject", "updateObject", "deleteObject", "restoreNodeRevision",
		"createAssetReferenceNode", "extractParentNodeToMemory",
		"createComment", "replyToComment", "editComment", "deleteComment",
		"resolveCommentThread", "reopenCommentThread", "deleteCommentThread", "setWorkerReportsTo",
		// The agent-task surface (hadron-cli#830 over server #1705/#1706):
		// these mutations carry no sessionRef argument, so the bound
		// worktree's session rides the X-Hadron-Session header — the worker
		// is the actor when one is bound, the person otherwise.
		"createAgentTask", "assignAgentTask", "reassignAgentTask",
		// #1585: worker assigners/creators are admitted by these server gates too.
		"disposeAgentTaskFinding", "cloneAgentTask", "createAgentTasks", "updateAgentTask",
		"startAgentTask", "recordAgentTaskProgress", "finishAgentTask", "handBackAgentTask", "rejectAgentTask",
		"cancelAgentTask", "parkAgentTask", "makeAgentTaskReady",
		// cli#1962: release is a cancel-grade act (cor:agt:050:09, V87).
		"releaseAgentTaskExternalId",
		"setAgentTaskPriority", "addAgentTaskBlocker", "removeAgentTaskBlocker",
		// cli#3916: the assignee or assigner sets and clears the waiting mark.
		"setAgentTaskWaiting", "clearAgentTaskWaiting",
		"acknowledgeAlarm",
		// #1664: owner-chain and assignee gates admit bound workers.
		"setReviewSchedule", "freezePullRequestHead", "assignReviewSeat",
		// cli#2189: a qa-engineer or coordinator worker links through its session.
		"linkDefectToPullRequest",
		"recordReviewVerdict", "recordReadyCall",
		// cli#3764: the withdrawal is judged and recorded as whoever sends it.
		// Without the session a bound worker's call was the holder's, and the
		// App-manager arm admitted what the worker's role would not.
		"withdrawReviewVerdict",
		// cli#3653: the ask is the one question write that records its actor
		// (Question.askedBy names the worker behind it); answer and retract
		// stay without a session, as the server's decider gates admit people.
		"askQuestion",
		// setModelFamilyAvailability is deliberately absent for no-flag calls
		// (#868), like setAgentTaskStallSchedule (#866). Explicit availability
		// instructions attach their verified session in the command (#2450),
		// not through this automatic middleware. A worker's OWN record stays
		// authored without the flag — the worker
		// may mark itself unavailable (cor:agt:060:08).
		"setWorkerAvailability",
		// #871 over server #1876 (cor:agt:070:05): a bound worker issues as
		// itself (the worker its target reports to); `--as-person` sends
		// none, for the target's holder or the App's manager.
		"issueHostOperation":
		return true
	default:
		// cli#4212 / cli#4258: the passkey-confirmed doors are authored too, and appLessWriteField is the one list of
		// them (they also decide the App-less handling above), so a sixth door is added there once.
		return appLessWriteField(field)
	}
}

func sameWriteBinding(a, b *binding) bool {
	return a != nil && b != nil && a.SessionID == b.SessionID && a.WorkerID == b.WorkerID && a.AppID == b.AppID && a.Server == b.Server
}
