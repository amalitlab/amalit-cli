package team

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostid"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
	"github.com/amalitlab/amalit-cli/v2/internal/urlsec"
)

// cli#4628 slice 2 (amalit-server#8997, cor:agt:020:03): the agent a host relaunches redeems the relaunch grant for its session's
// new credential. The grant is the only credential of this act, so:
//
//   - it is read from the environment (EnvRelaunchGrant) and nowhere else: there is no flag to carry it, so it is never on an
//     argument list, in shell history or in `ps`;
//   - the request is built WITHOUT a token, even when one is stored, and never reads the session credential: the server refuses a
//     request that carries any bearer (REDEEM_TAKES_NO_BEARER), and a host key never redeems;
//   - a plain-http server is refused before anything is sent, as for a token;
//   - the grant is never sent twice: an answer that did not arrive may mean it is spent, so the outcome is reported unknown;
//   - the new credential goes into the credential store through keepReissued (the same writer as the person's reissue) and into
//     no stream, error, log or --json.

// EnvRelaunchGrant is the single-use grant a host passes to the agent it relaunches, beside AMALIT_HOST_ID and AMALIT_SESSION_ID.
// It is its own variable (never AMALIT_LAUNCH_GRANT, which starts a session), and the host's scrub lists carry it.
const EnvRelaunchGrant = "AMALIT_RELAUNCH_GRANT"

const redeemRelaunchExits = `Exit codes: 0 the new credential was kept, 2 the environment lacks a grant, a host id or a session id (or
a flag was given: there is none), 5 the grant or the session was refused (the reason is printed), 7 the answer did not arrive
(the grant may be spent: nothing was sent again) or the server accepts no session credentials now (nothing was redeemed),
1 anything else, including a credential that could not be kept.`

type redeemRelaunchDTO struct {
	SessionID          string `json:"sessionId"`
	WorkerID           string `json:"workerId,omitempty"`
	Server             string `json:"server,omitempty"`
	CredentialKept     bool   `json:"credentialKept"`
	CredentialAccepted bool   `json:"credentialAccepted"`
}

func newCmdSessionRedeemRelaunch(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "redeem-relaunch",
		Short: "Redeem the relaunch grant a host gave this agent for its session's new credential",
		Long: `Redeem the relaunch grant that the host which relaunched this agent put in its environment, for the open session's
new credential. The host sets three variables beside the agent: AMALIT_RELAUNCH_GRANT (single-use), AMALIT_HOST_ID and
AMALIT_SESSION_ID. This command reads them from the environment only; there is no flag for the grant, so it is never on a
command line.

The request carries no login and no session credential: the grant is its only credential, and the server refuses any other. A
server that is not https (other than a local one) is refused before anything is sent. The grant is single-use and never sent
twice: if the answer does not arrive, the grant may be spent, and the command says so instead of trying again. The new
credential is kept in the CLI's credential store (per session and server, mode 0600, outside the worktree) and never printed:
not on stdout, stderr or in --json.

When the server accepts no session credentials, nothing is redeemed and the grant is unspent; this does not promise the session
continues. A grant that is refused says why: if the person no longer holds, or may not hold, the worker, it says so and points
to whoever manages the App; for another reason that needs the worker bound again, the person binds it with ` + "`amalit team session start`" + `.

` + redeemRelaunchExits,
		Example: `  amalit team session redeem-relaunch`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			grant := strings.TrimSpace(os.Getenv(EnvRelaunchGrant))
			hostID := strings.TrimSpace(os.Getenv(sessioncred.EnvHostID))
			sessionID := strings.TrimSpace(os.Getenv(sessioncred.EnvSession))
			// A child process of this command must not inherit the grant, spent or not.
			_ = os.Unsetenv(EnvRelaunchGrant)
			switch {
			case grant == "":
				return exitcode.Newf(exitcode.Usage, "$%s is not set: the host that relaunched this agent sets it, and there is no flag for it", EnvRelaunchGrant)
			case hostID == "":
				return exitcode.Newf(exitcode.Usage, "$%s is not set: the host that relaunched this agent sets it beside the relaunch grant", sessioncred.EnvHostID)
			case !hostid.Valid(hostID):
				return exitcode.Newf(exitcode.Usage, "$%s is not a host id (%d characters)", sessioncred.EnvHostID, len(hostID))
			case sessionID == "":
				return exitcode.Newf(exitcode.Usage, "$%s is not set: the host that relaunched this agent sets it beside the relaunch grant", sessioncred.EnvSession)
			}
			server, err := f.Server()
			if err != nil {
				return err
			}
			// The grant is the host's for the server it launched this agent against: a higher-ranked setting (a flag, a context)
			// that names another server would send a single-use grant to one that did not issue it.
			if launched := strings.TrimSpace(os.Getenv(config.EnvLaunchedServer)); launched != "" && normalizedServer(launched) != normalizedServer(server) {
				return exitcode.Newf(exitcode.Usage, "this agent was launched against another server than the one selected (%s): the relaunch grant is that server's, so nothing was sent", urlsec.Redact(server))
			}
			// The grant is a credential: it rides only where a token would.
			if err := api.RequireSecureURL(server, grant); err != nil {
				return err
			}
			// No token, even when one is stored: the server refuses any bearer.
			client, err := api.NewClient(server, "", f.HTTPClient, api.WithDeliveryPending(f.DeliveryPending))
			if err != nil {
				return err
			}
			resp, err := gen.RedeemRelaunchGrant(cmd.Context(), client, &gen.RedeemRelaunchGrantInput{RelaunchGrant: grant, HostId: hostID, SessionId: sessionID})
			if err != nil {
				return relaunchRefusal(err, sessioncred.NewSecret(grant))
			}
			if resp == nil || resp.RedeemRelaunchGrant == nil {
				return exitcode.New(exitcode.Unavailable, fmt.Errorf("the server answered no session, so the outcome is not known: the relaunch grant may be spent, so nothing was sent again. Ask the person who holds the worker to run `amalit team session reissue-credential --as-person`"))
			}
			r := resp.RedeemRelaunchGrant
			workerID, appID := "", ""
			if r.WorkerId != nil {
				workerID = *r.WorkerId
			}
			if r.SessionWorker != nil {
				appID = r.SessionWorker.AppId
			}
			kept, kerr := keepCredential(f, server, r.Id, workerID, appID, r.Credential, r.CredentialAccepted, redeemRecoveryText)
			if kerr != nil {
				return kerr
			}
			dto := redeemRelaunchDTO{SessionID: r.Id, WorkerID: workerID, Server: urlsec.Redact(server), CredentialKept: kept, CredentialAccepted: r.CredentialAccepted}
			if kept {
				fmt.Fprintf(f.IOStreams.ErrOut, "note: the relaunch grant was redeemed and the new credential of session %s is kept, never shown\n", output.SafeLine(r.Id, 128))
			} else {
				fmt.Fprintln(f.IOStreams.ErrOut, "note: the server does not accept session credentials, so none was issued; this session runs without one")
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "session %s: relaunch redeemed, credential kept=%t\n", output.SafeLine(r.Id, 128), kept)
				return err
			})
		},
	}
	return cmd
}

// relaunchRefusal maps a failed redeemRelaunchGrant. The grant is redacted from anything it could appear in, and a refusal is
// final: the grant is never sent again, and nothing is tried under another identity.
func relaunchRefusal(err error, grant sessioncred.Secret) error {
	switch {
	case api.HasErrorCode(err, "LAUNCH_REDEEM_UNAVAILABLE"):
		return exitcode.Newf(exitcode.Unavailable, "the server accepts no session credentials now, so nothing was redeemed and the relaunch grant is unspent. This does not promise the session continues: it may end before credentials are back")
	case api.HasErrorCode(err, "LAUNCH_GRANT_INVALID"):
		return api.WithServerCode(exitcode.Newf(exitcode.Conflict, "the relaunch grant is not good: it is unknown, used, revoked or expired, or it is another host's or another session's. It was not sent again"), err)
	case api.HasErrorCode(err, "REDEEM_TAKES_NO_BEARER"):
		return exitcode.Newf(exitcode.Error, "the server refused the redeem because a bearer was presented; this command sends none, so something between here and the server added one. The grant was not sent again")
	case api.HasErrorCode(err, "RELAUNCH_REFUSED"):
		reason, _ := api.ErrorCodeExtension(err, "RELAUNCH_REFUSED", "reason")
		return api.WithServerCode(exitcode.Newf(exitcode.Conflict, "the relaunch was refused: %s", relaunchReasonText(strings.TrimSpace(reason))), err)
	}
	mapped := api.MapErrorKeepingCode(err)
	if api.IsUnknownOutcome(mapped) {
		return exitcode.New(exitcode.Unavailable, fmt.Errorf("the answer did not arrive, so the relaunch grant may be spent: nothing was sent again. Ask the person who holds the worker to run `amalit team session reissue-credential --as-person`"))
	}
	return exitcode.New(exitcode.FromError(mapped), fmt.Errorf("%s", sessioncred.Redact(mapped.Error(), grant)))
}

// relaunchReasonText is what to do about a refused relaunch, by the server's reason. A lost hold never suggests binding again.
func relaunchReasonText(reason string) string {
	r := output.SafeLine(reason, 64)
	switch reason {
	case "holder-may-not-hold", "hold-changed":
		return r + ": the person no longer holds this worker, or may not hold it, so binding it again would be refused. Ask whoever manages the App"
	case "host-permission-withdrawn":
		return r + ": the person's permission for this host is gone, so this host may not relaunch it. Ask the person to give it again (`amalit team host consent give`)"
	case "session-ended", "session-expired", "session-rebound", "session-deleted", "session-dormant", "issued-before-switch-on":
		return r + ": the person binds the worker again with `amalit team session start --as <worker>`"
	case "worker-retired", "holder-deleted":
		return r + ": the worker or its holder is gone, so there is nothing to bind again. Ask whoever manages the App"
	case "not-host-launched":
		return r + ": this session was not launched by a host, so it has no relaunch. The person reissues with `amalit team session reissue-credential --as-person`"
	case "no-credential":
		return r + ": this session has no credential to replace"
	case "":
		return "the server gave no reason"
	}
	return r
}
