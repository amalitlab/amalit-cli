package team

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostid"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// redeemLaunchStart is a host-launched agent's start with NO bearer (cli#4537, amalit-server#8996): the launch grant is the
// only credential, the host's own id (AMALIT_HOST_ID, set beside the grant by the host that launched this agent, never guessed
// from the machine name) names the host that runs the act, and the answer carries the session's credential once. It returns
// the answer shaped as a startSession answer, so the bind that follows is the one a grant start always had. A nil answer with a
// nil error means "start with the holder's token as before", which happens only when:
//
//   - there is no grant (an ordinary start),
//   - the host passed no host id (a host older than this change; nothing to redeem with), or
//   - the server says redeeming is not available (LAUNCH_REDEEM_UNAVAILABLE, the switch is off) or does not have the operation
//     at all, which is said on stderr.
//
// Every other outcome is final. A refusal (LAUNCH_GRANT_INVALID, NO_HOST_PERMISSION, LAUNCH_REFUSED, anything) fails the start
// with its reason and falls back to nothing: the holder's token is not a way around a host the holder never gave permission
// for. An answer that did not arrive is not a refusal: the grant may be spent and a session bound, so the outcome is reported
// unknown and nothing is sent again.
//
// The client built here holds no token even when one is stored, and the check that keeps a bearer off a plain http server
// applies to the grant as it does to a token. The grant is read from the environment by the caller, never a command line, and
// is in no message printed here.
func redeemLaunchStart(ctx context.Context, f *cmdutil.Factory, grant string, input *gen.SessionInput) (*gen.StartTeamSessionResponse, error) {
	if strings.TrimSpace(grant) == "" {
		return nil, nil
	}
	hostID := strings.TrimSpace(os.Getenv(sessioncred.EnvHostID))
	if hostID == "" {
		return nil, nil
	}
	if !hostid.Valid(hostID) {
		return nil, exitcode.Newf(exitcode.Usage, "$%s is not a host id (%d characters); the host that launched this agent sets it beside the launch grant, and it is not guessed", sessioncred.EnvHostID, len(hostID))
	}
	server, err := f.Server()
	if err != nil {
		return nil, err
	}
	// The grant is a credential: it rides only where a token would.
	if err := api.RequireSecureURL(server, grant); err != nil {
		return nil, err
	}
	client, err := api.NewClient(server, "", f.HTTPClient, api.WithDeliveryPending(f.DeliveryPending))
	if err != nil {
		return nil, err
	}
	out, err := gen.RedeemLaunchGrant(ctx, client, &gen.RedeemLaunchGrantInput{
		LaunchGrant:          grant,
		HostId:               hostID,
		Id:                   input.Id,
		WorkerRef:            input.WorkerRef,
		Host:                 input.Host,
		Repo:                 input.Repo,
		Branch:               input.Branch,
		Tool:                 input.Tool,
		TranscriptPath:       input.TranscriptPath,
		LlmModel:             input.LlmModel,
		AccountLabel:         input.AccountLabel,
		StartSettingsApplied: input.StartSettingsApplied,
		Effort:               input.Effort,
		Family:               input.Family,
		Language:             input.Language,
		Plan:                 input.Plan,
		PrNumber:             input.PrNumber,
		Type:                 input.Type,
	})
	if err != nil {
		switch {
		case api.ServerCodeOf(err) == "LAUNCH_REDEEM_UNAVAILABLE", api.IsFrameworkValidationRejectingSuccessor(err, "redeemLaunchGrant", []string{"credential", "credentialAccepted", "boundWorker"}, []string{"RedeemLaunchGrantInput"}):
			fmt.Fprintln(f.IOStreams.ErrOut, "note: the server does not take a launch redeem (no session credentials yet), so this start runs on your own token, as launches did before")
			return nil, nil
		}
		mapped := api.MapErrorKeepingCode(err)
		if api.IsUnknownOutcome(mapped) {
			return nil, exitcode.New(exitcode.Unavailable, fmt.Errorf("the answer to the launch redeem did not arrive (%s): the launch grant may be spent and a session bound, so nothing was sent again and no fallback was tried; run `amalit team session start` with no arguments to recover the session if there is one", api.UnknownOutcomeCause(mapped)))
		}
		return nil, mapped
	}
	if out == nil || out.RedeemLaunchGrant == nil {
		return nil, exitcode.Newf(exitcode.Error, "server returned no session for the launch redeem; the grant may be spent, so nothing was sent again — run `amalit team session start` with no arguments to recover the session if there is one")
	}
	r := out.RedeemLaunchGrant
	started := &gen.StartTeamSessionStartSession{
		TeamSessionFields:  r.TeamSessionFields,
		Credential:         r.Credential,
		CredentialAccepted: r.CredentialAccepted,
	}
	if r.BoundWorker != nil {
		// the bind's own briefing (cli#947): a redeemed start renders it as a plain one does
		started.BoundWorker = &gen.StartTeamSessionStartSessionBoundWorker{Prompt: r.BoundWorker.Prompt}
	}
	return &gen.StartTeamSessionResponse{StartSession: started}, nil
}

// deniedClient answers every call with the error that kept a client from being built: a start that may redeem opens without a
// login, and anything before the redeem that does need one fails exactly as it did before.
type deniedClient struct{ err error }

func (d deniedClient) MakeRequest(context.Context, *graphql.Request, *graphql.Response) error {
	return d.err
}

// canRedeemWithoutLogin: the missing login is the only thing wrong, and this start is a launch that can redeem with no token.
func canRedeemWithoutLogin(grant, workerID string, err error) bool {
	return strings.TrimSpace(grant) != "" && workerID == "" && strings.TrimSpace(os.Getenv(sessioncred.EnvHostID)) != "" &&
		exitcode.FromError(err) == exitcode.AuthRequired
}

// sessionClientAfterRedeem is the client the rest of a redeemed bind uses: the session's own credential, when the bind answered
// one the server accepts. The credential goes to the transport only. When it cannot be used and the start had no login to fall
// back on (client is the denied one), the session is bound on the server and nothing more can be asked: that is said plainly,
// naming the session, instead of failing the next call with a sign-in error.
func sessionClientAfterRedeem(f *cmdutil.Factory, resp *gen.StartTeamSessionResponse, current graphql.Client) (graphql.Client, error) {
	_, noLogin := current.(deniedClient)
	unusable := func(why string) (graphql.Client, error) {
		if !noLogin {
			return current, nil // a client with a login carries on exactly as a plain start does
		}
		if resp == nil || resp.StartSession == nil || resp.StartSession.Id == "" {
			return nil, exitcode.Newf(exitcode.Error, "the launch redeem answered no session, and this host has no login to look for one with; nothing more was sent. Run `amalit auth login` here and `amalit team session start` to recover it")
		}
		id := resp.StartSession.Id
		return nil, exitcode.Newf(exitcode.Error, "the launch was redeemed and worker session %s is bound on the server, but %s and this host has no login to finish the bind with; nothing more was sent. Run `amalit auth login` here, or end the session with `amalit team session end --session %s` from an account that holds the worker", id, why, id)
	}
	if resp == nil || resp.StartSession == nil || resp.StartSession.Credential == nil {
		return unusable("the server did not hand back a session credential")
	}
	if !resp.StartSession.CredentialAccepted {
		return unusable("the server does not accept session credentials yet")
	}
	secret := sessioncred.NewSecret(strings.TrimSpace(*resp.StartSession.Credential))
	if !secret.Valid() {
		return unusable("the credential it answered is not one this CLI recognizes")
	}
	server, err := f.Server()
	if err != nil {
		return unusable("this host cannot name the server to carry on with")
	}
	c, err := api.NewClient(server, secret.Reveal(), f.HTTPClient, api.WithDeliveryPending(f.DeliveryPending), api.WithCredentialSent(f.Credentials(), api.CredentialSession))
	if err != nil {
		return unusable("a client for the session credential could not be built")
	}
	return c, nil
}
