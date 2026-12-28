package team

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// keepSessionCredential keeps the credential a bind answered, once (cli#4537, amalit-server#1880 item 1). It is the only
// place a returned credential is read: it goes into the credential store and nowhere else (not into the binding file, which
// lives in the worktree, not into a DTO, a log or a line). Two lines of stderr say which mode the session runs in, so the
// holder's-token mode is stated, never silent:
//
//   - accepted: the session acts on its own credential; --as-me is the person's way out for one command.
//   - not accepted (the server's switch is off): the credential is kept but not used, and the session runs on the holder's
//     token as every session did; bind again once the server accepts session credentials.
//
// A credential that cannot be kept is said too, since it is answered once and the session then runs on the holder's token. It
// never fails the bind and never rolls it back: the session is open and usable. Nothing here holds the credential in an error.
func keepSessionCredential(f *cmdutil.Factory, server, sessionID, workerID, appID string, credential *string, accepted bool) {
	if credential == nil || strings.TrimSpace(*credential) == "" {
		return // a bind with the holder's own token, a session with no worker, or a resume of a session that was already open
	}
	secret := sessioncred.NewSecret(strings.TrimSpace(*credential))
	if !secret.Valid() {
		fmt.Fprintln(f.IOStreams.ErrOut, "note: the server answered a session credential in a form this CLI does not recognize, so it was not kept; this session runs on your own token")
		return
	}
	st, err := openSessionStore(f)
	if err == nil {
		st.Prune(server, time.Now().Add(-sessioncred.PruneAge))
		err = st.Save(sessioncred.Record{SessionID: sessionID, WorkerID: workerID, AppID: appID, Server: server, Accepted: accepted, Credential: secret})
	}
	if err != nil {
		fmt.Fprintf(f.IOStreams.ErrOut, "note: the session credential could not be kept (%s); this session runs on your own token\n", sessioncred.Redact(err.Error(), secret))
		return
	}
	if accepted {
		fmt.Fprintln(f.IOStreams.ErrOut, "note: this session runs on its own credential, kept for it and never shown; add --as-me to a command that is your own act")
		return
	}
	fmt.Fprintln(f.IOStreams.ErrOut, "note: the server does not accept session credentials yet, so this session runs on your own token; its credential is kept and is not used, so bind again with `amalit team session start` once the server accepts them")
}

func openSessionStore(f *cmdutil.Factory) (*sessioncred.Store, error) {
	if f.SessionStoreFn != nil {
		return f.SessionStoreFn()
	}
	return sessioncred.Default()
}

// dropSessionCredential removes a session's kept credential: its session ended, or its binding was replaced. Best effort:
// a record that cannot be removed is a stale file for a dead session, which the server refuses anyway.
func dropSessionCredential(f *cmdutil.Factory, server, sessionID string) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(server) == "" {
		return
	}
	if st, err := openSessionStore(f); err == nil {
		_ = st.Delete(server, sessionID)
	}
}

// dropReplacedCredential drops the kept credential of the session a bind replaces, but only when the replacement is the SAME
// worker's next session (a reset): its record has then served its purpose. A bind that replaces ANOTHER worker's binding leaves
// that session's record in place: the other worker's own process still names its session in its environment, and the record is
// what lets the selector see it is not this worktree's worker and refuse instead of sending the new worker's credential for it
// (S3). The record goes when that session ends.
func dropReplacedCredential(f *cmdutil.Factory, server string, existing *binding, newSessionID, newWorkerID string) {
	if existing == nil || existing.SessionID == "" || existing.SessionID == newSessionID {
		return
	}
	if existing.WorkerID != newWorkerID {
		return
	}
	dropSessionCredential(f, server, existing.SessionID)
}

// withCredentialFieldFallback wraps a client for the two binds that select the session credential (cli#4537, ruled by Peter on
// BLIND F2): a server older than the schema that added Session.credential refuses the whole document at validation, before
// anything runs. Only then, and only when every error is that validation refusal of `credential` (with `credentialAccepted`),
// the same request is sent once more without those two fields. Nothing was executed the first time, so the retry is not a second
// write. The bind it makes is the not-accepted case: no credential comes back, none is kept, and the session runs on the holder's
// token as before, said on stderr. Any other refusal is returned as it came.
func withCredentialFieldFallback(f *cmdutil.Factory, inner graphql.Client) graphql.Client {
	return credentialFieldFallback{inner: inner, f: f}
}

type credentialFieldFallback struct {
	inner graphql.Client
	f     *cmdutil.Factory
}

var credentialFieldLine = regexp.MustCompile(`(?m)^[ \t]*credential(Accepted)?[ \t]*\r?\n`)

func (c credentialFieldFallback) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	data := resp.Data
	err := c.inner.MakeRequest(ctx, req, resp)
	if err == nil || (req.OpName != "StartTeamSession" && req.OpName != "ResumeTeamSession") ||
		!api.IsFrameworkValidationRejectingSuccessor(err, "credential", []string{"credentialAccepted"}, nil) {
		return err
	}
	stripped := *req
	stripped.Query = credentialFieldLine.ReplaceAllString(req.Query, "")
	if stripped.Query == req.Query {
		return err
	}
	fmt.Fprintln(c.f.IOStreams.ErrOut, "note: this server does not return session credentials yet, so this session runs on your own token, as sessions did before")
	// the refusal's `"data": null` replaced the destination the generated code decodes into: put it back
	resp.Data, resp.Errors = data, nil
	return c.inner.MakeRequest(ctx, &stripped, resp)
}
