package team

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#3695 (hadron-server#6159 / #6241, cor:agt:080:24, cor:acl:140:02): the
// named App grants WORKERS_STAFF and APP_MEMBERS moved to signed Grants of the
// actions workers.staff and app.members, which a worker or an Agent may hold.
// An AppGrant of either name allows nothing since #6241, and the server is to
// drop both names from AppGrantName once the clients have moved, so `team grant
// add` never sends them to grantApp. `rm` still revokes a pre-fold AppGrant row
// of the name, reported as the AppGrant it is, never as a Grant.
// TICKER_SUBSCRIBE_WORKERS stays on grantApp / revokeAppGrant (Q3).
var foldedAppGrantActions = map[gen.AppGrantName]string{
	gen.AppGrantNameWorkersStaff: "workers.staff",
	gen.AppGrantNameAppMembers:   "app.members",
}

// foldedGrantPage is the appGrants page size the rm scan asks for: the
// server's own ceiling, so an App with many grants takes few reads.
const foldedGrantPage = 200

// grantEndStates are exactly the five end states of GrantState (cor:acl:140:03):
// a grant in one allows nothing, and revokeGrant returns it as it is (the first
// end stands; an EXPIRED or SPENT grant is not stamped either: hadron-server
// lib/grants/manage.ts endGrant). rm revokes only the other two, PENDING and
// ACTIVE. A state the server adds must be placed here or among those two
// (TestGrantRmFoldedRevokesOnlyPendingAndActive4116 walks the enum).
var grantEndStates = map[gen.GrantState]bool{
	gen.GrantStateRevoked:    true,
	gen.GrantStateWithdrawn:  true,
	gen.GrantStateHolderGone: true,
	gen.GrantStateExpired:    true,
	gen.GrantStateSpent:      true,
}

// foldedRevokeDTO is rm's --json for a folded name: every Grant it revoked, and
// the pre-fold AppGrant row it revoked, or null when there was none.
type foldedRevokeDTO struct {
	Grants   []managerGrantDTO `json:"grants"`
	AppGrant *appGrantDTO      `json:"appGrant"`
}

func foldedHolderKind(holder string) gen.GrantHolderKind {
	if holder == "agent" {
		return gen.GrantHolderKindAgent
	}
	return gen.GrantHolderKindWorker
}

// foldedHolderID resolves the holder ref to the id createGrant and appGrants
// carry: a worker by id, URN or name in the App, an Agent by id or URN.
//
// A stored Agent id (32 lowercase hex) is sent as it is, with no agent(ref:)
// call: that read answers not-found for a private Agent the caller cannot read,
// while createGrant, appGrants and revokeGrant judge the caller on the App
// (cor:acl:140:05), so a manager can name an Agent installed in their App by its
// id. The server refuses an id that is not installed and licensed in the App
// with the same answer as one that names no Agent. remove picks the hint's
// source of the id (#4115).
func foldedHolderID(ctx context.Context, client graphql.Client, appRef, holder, ref string, remove bool) (string, error) {
	if holder != "agent" {
		return resolveWorkerID(ctx, client, appRef, ref)
	}
	ref = strings.TrimSpace(ref)
	if cmdutil.IsBareID(ref) {
		return ref, nil
	}
	notFound := func() error {
		return exitcode.Newf(exitcode.NotFound, "no agent has that ref (the ref given is not shown); %s", agentIDHint(remove))
	}
	resp, err := gen.TeamGrantHolderAgent(ctx, client, ref)
	if err != nil {
		if api.HasErrorCode(err, "AGENT_NOT_FOUND") || api.HasErrorCode(err, "NOT_FOUND") {
			return "", notFound()
		}
		return "", api.MapError(err)
	}
	if resp == nil || resp.Agent == nil || resp.Agent.Id == "" {
		return "", notFound()
	}
	return resp.Agent.Id, nil
}

// agentIDHint is the one hint a not-found Agent ref carries. It reads the same
// whether or not the Agent exists, names no Agent and promises no list: an Agent
// the caller cannot read is indistinguishable from one that is not there
// (cor:acl:110:02). For rm the id is the holder id in the App's grant list; for
// add the CLI cannot list it, so it comes from whoever manages the Agent.
func agentIDHint(remove bool) string {
	if remove {
		return "an Agent you cannot read can be named by its id: the holder id in the App's grant list ('amalit team grant app-list <app>')"
	}
	return "an Agent you cannot read can be named by its id: ask whoever manages that Agent for it"
}

// addFoldedGrant creates the pending Grant of the folded name's action. It goes
// as the signed-in person naming the App (createGrant is not an authored write,
// so no worker session rides it): a person who manages the App gives it, and it
// allows nothing until a person signs it (cor:acl:140:04, :07).
func addFoldedGrant(ctx context.Context, f *cmdutil.Factory, client graphql.Client, appRef, holder, holderRef, reason string, name gen.AppGrantName) error {
	id, err := foldedHolderID(ctx, client, appRef, holder, holderRef, false)
	if err != nil {
		return err
	}
	app := appRef
	in := gen.CreateGrantInput{Action: foldedAppGrantActions[name], Values: json.RawMessage(`{}`), HolderKind: foldedHolderKind(holder), HolderRef: id, Reason: strings.TrimSpace(reason), AppRef: &app}
	resp, err := gen.TeamCreateGrant(ctx, client, &in)
	if err != nil {
		return cmdutil.MapGrantSigningError(err)
	}
	if resp == nil || resp.CreateGrant == nil {
		return exitcode.Newf(exitcode.Error, "server returned no grant result")
	}
	dto := managerGrantFrom(&resp.CreateGrant.GrantManagerFields)
	if !f.JSON {
		_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "created a pending %s grant; it allows nothing until a person signs it; next: amalit team grant request-signature %s\n", output.SafeCell(dto.Action), output.SafeCell(dto.ID))
	}
	return writeManagerGrant(f, dto)
}

// liveFoldedGrants pages the App's grants to exhaustion (cli#23: one page is
// never the whole list) and keeps the holder's pending and active grants of action.
func liveFoldedGrants(ctx context.Context, client graphql.Client, appRef, action string, kind gen.GrantHolderKind, holderID string) ([]string, error) {
	var ids []string
	for offset := 0; ; {
		resp, err := gen.TeamAppGrants(ctx, client, appRef, foldedGrantPage, offset)
		if err != nil {
			return nil, api.MapError(err)
		}
		if resp == nil || resp.AppGrants == nil {
			return nil, exitcode.Newf(exitcode.Error, "server returned no grants page")
		}
		for _, g := range resp.AppGrants.Items {
			if g != nil && g.Action == action && g.HolderKind == kind && g.HolderId == holderID && !grantEndStates[g.State] {
				ids = append(ids, g.Id)
			}
		}
		offset += len(resp.AppGrants.Items)
		if len(resp.AppGrants.Items) == 0 || offset >= resp.AppGrants.Total {
			return ids, nil
		}
	}
}

// revokePreFoldRow revokes a worker's pre-fold AppGrant row of a folded name,
// through an operation whose document names the value as a literal.
//
// TODO(hadron-server#6159): delete this step, its four operations and
// preFoldGone once the server has dropped WORKERS_STAFF and APP_MEMBERS from
// AppGrantName; from then on every call is refused statically and tolerated.
func revokePreFoldRow(ctx context.Context, client graphql.Client, appRef, workerID string, name gen.AppGrantName, claim *gen.ActInstructionInput) (*gen.TeamAppGrantFields, error) {
	switch {
	case name == gen.AppGrantNameWorkersStaff && claim == nil:
		r, err := gen.TeamPreFoldGrantRmWorkersStaff(ctx, client, appRef, workerID)
		if r == nil || r.RevokeAppGrant == nil {
			return nil, err
		}
		return &r.RevokeAppGrant.TeamAppGrantFields, err
	case name == gen.AppGrantNameWorkersStaff:
		r, err := gen.TeamPreFoldGrantRmWorkersStaffInstructed(ctx, client, appRef, workerID, claim)
		if r == nil || r.RevokeAppGrant == nil {
			return nil, err
		}
		return &r.RevokeAppGrant.TeamAppGrantFields, err
	case name == gen.AppGrantNameAppMembers && claim == nil:
		r, err := gen.TeamPreFoldGrantRmAppMembers(ctx, client, appRef, workerID)
		if r == nil || r.RevokeAppGrant == nil {
			return nil, err
		}
		return &r.RevokeAppGrant.TeamAppGrantFields, err
	case name == gen.AppGrantNameAppMembers:
		r, err := gen.TeamPreFoldGrantRmAppMembersInstructed(ctx, client, appRef, workerID, claim)
		if r == nil || r.RevokeAppGrant == nil {
			return nil, err
		}
		return &r.RevokeAppGrant.TeamAppGrantFields, err
	default:
		return nil, exitcode.Newf(exitcode.Error, "internal: no pre-fold revoke for this grant name")
	}
}

// preFoldGone reports a pre-fold revoke answer that means there is no such row
// to revoke, and nothing else: every error must be one of the two (a mixed
// answer is a real refusal, cli#3741). APP_GRANT_NOT_FOUND from the resolver
// itself (hadron-server resolvers.ticker.ts changeGrant) means no live row. A
// static validation refusal of the name's literal means the server's
// AppGrantName no longer has it (#6159), so it can hold no such row. The
// concealed BAD_USER_INPUT is never read as either: it covers unrelated input
// too (findings:new-enum-variable-coercion-hides-schema-skew).
func preFoldGone(err error, name gen.AppGrantName) bool {
	return api.OnlyErrorCodesAtField(err, "revokeAppGrant", "APP_GRANT_NOT_FOUND") || api.IsGraphQLValidationOnlyFor(err, string(name))
}

// rmFoldedGrant revokes every pending or active Grant of the folded name's action that
// the holder has in the App, then, for a worker, a pre-fold AppGrant row of the
// name. The App's grants are read as the person (a worker session reads an
// empty page); the revocations carry the instruction when one was given.
func rmFoldedGrant(readCtx context.Context, f *cmdutil.Factory, client graphql.Client, writeCtx context.Context, appRef, holder, holderRef string, name gen.AppGrantName, claim *gen.ActInstructionInput) error {
	id, err := foldedHolderID(readCtx, client, appRef, holder, holderRef, true)
	if err != nil {
		return err
	}
	ids, err := liveFoldedGrants(readCtx, client, appRef, foldedAppGrantActions[name], foldedHolderKind(holder), id)
	if err != nil {
		return err
	}
	dto := foldedRevokeDTO{Grants: []managerGrantDTO{}}
	// failAfter ends the command on err. It names what this run revoked, and what
	// it did not try (grants after the one that failed, and the pre-fold row), so
	// the user is never left guessing what is still live (cli#4125 item 1).
	var stillLive []string
	failAfter := func(err error, notTried []string) error {
		if len(dto.Grants) > 0 || dto.AppGrant != nil {
			revoked := make([]string, 0, len(dto.Grants)+1)
			for _, g := range dto.Grants {
				revoked = append(revoked, output.SafeCell(g.ID))
			}
			// The earlier App grant is revoked after the signed ones: when the loop fails at
			// its end, the note names it too, or the user would think it is still live.
			if dto.AppGrant != nil {
				revoked = append(revoked, "App grant "+output.SafeCell(dto.AppGrant.ID))
			}
			_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "note: revoked before the failure: %s\n", strings.Join(revoked, ", "))
		}
		if len(stillLive) > 0 {
			_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "note: still live after its revoke: %s\n", strings.Join(stillLive, ", "))
		}
		if len(notTried) > 0 {
			_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "note: not tried: %s\n", strings.Join(notTried, ", "))
		}
		return err
	}
	// notTriedFrom lists the grants from index i on, and the earlier App grant
	// when this is a worker's rm (it is tried last).
	notTriedFrom := func(i int) []string {
		out := make([]string, 0, len(ids)-i+1)
		for _, gid := range ids[i:] {
			out = append(out, output.SafeCell(gid))
		}
		if holder != "agent" {
			out = append(out, "the earlier App grant")
		}
		return out
	}
	// stillLive collects each revoke the server answered PENDING or ACTIVE. Such a
	// revoke does not stop the loop: a revoke only narrows access, so trying the
	// rest never widens anything, and the failure at the end names every grant
	// still live. An error (a refusal, a broken connection) does stop it, as the
	// next call would meet the same fault; what was not tried is named.
	for i, gid := range ids {
		var g *gen.GrantManagerFields
		if claim == nil {
			resp, e := gen.TeamRevokeGrant(writeCtx, client, gid)
			if e != nil {
				return failAfter(api.MapError(e), notTriedFrom(i+1))
			}
			if resp != nil && resp.RevokeGrant != nil {
				g = &resp.RevokeGrant.GrantManagerFields
			}
		} else {
			resp, e := gen.TeamRevokeGrantInstructed(writeCtx, client, gid, claim)
			if e != nil {
				return failAfter(api.MapError(e), notTriedFrom(i+1))
			}
			if resp != nil && resp.RevokeGrant != nil {
				g = &resp.RevokeGrant.GrantManagerFields
			}
		}
		if g == nil {
			return failAfter(exitcode.Newf(exitcode.Error, "server returned no grant result for %s", output.SafeCell(gid)), notTriedFrom(i+1))
		}
		switch {
		case g.State == gen.GrantStateRevoked:
			dto.Grants = append(dto.Grants, managerGrantFrom(g))
		case grantEndStates[g.State]:
			// It ended (withdrawn, holder gone, expired or spent) between the read
			// and this call, and the server returned it as it is: not revoked by
			// this command, and said so (cli#4116 item 12). One revoked by someone
			// else in that gap is answered REVOKED, which the case above lists
			// with the grants this run revoked, with no note: the server does not
			// say who ended it.
			_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "note: grant %s had already ended (%s) and was not revoked\n", output.SafeCell(g.Id), output.SafeCell(string(g.State)))
		default:
			// revokeGrant ends a grant at once (cor:acl:140:05): an answer still
			// PENDING or ACTIVE means the revoke did not take (cli#4116 item 14).
			stillLive = append(stillLive, fmt.Sprintf("%s came back %s", output.SafeCell(g.Id), output.SafeCell(string(g.State))))
		}
	}
	if holder != "agent" {
		g, e := revokePreFoldRow(writeCtx, client, appRef, id, name, claim)
		switch {
		case e != nil && !preFoldGone(e, name):
			return failAfter(api.MapError(e), nil)
		case e == nil && g != nil && g.App != nil && g.Worker != nil:
			dto.AppGrant = &appGrantDTO{ID: g.Id, AppID: g.App.Id, WorkerID: g.Worker.Id, Name: string(g.Name), GrantedAt: g.GrantedAt, RevokedAt: g.RevokedAt}
		case e == nil:
			return failAfter(exitcode.Newf(exitcode.Error, "the earlier App grant was revoked, but the server returned it without its App or worker"), nil)
		}
	}
	if len(stillLive) > 0 {
		return failAfter(exitcode.Newf(exitcode.Error, "%d grant(s) still live, %s: the revoke did not take", len(stillLive), strings.Join(stillLive, "; ")), nil)
	}
	if len(dto.Grants) == 0 && dto.AppGrant == nil {
		return exitcode.Newf(exitcode.NotFound, "the %s named holds no live grant of that name in this App (the ref given is not shown): nothing was revoked", holder)
	}
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		for _, g := range dto.Grants {
			if _, e := fmt.Fprintf(w, "Grant %s: %s for %s %s in App %s; state %s; revoked %s\n", output.SafeCell(g.ID), output.SafeCell(g.Action), strings.ToLower(output.SafeCell(g.HolderKind)), output.SafeCell(g.HolderID), output.SafeCell(g.AppID), output.SafeCell(g.State), output.SafeCell(dashIfNil(g.RevokedAt))); e != nil {
				return e
			}
		}
		if d := dto.AppGrant; d != nil {
			_, e := fmt.Fprintf(w, "App grant %s (given before the move to signed grants): %s for worker %s in App %s; granted %s; revoked %s\n", output.SafeCell(d.ID), output.SafeCell(d.Name), output.SafeCell(d.WorkerID), output.SafeCell(d.AppID), output.SafeCell(d.GrantedAt), output.SafeCell(strOr(d.RevokedAt)))
			return e
		}
		return nil
	})
}
