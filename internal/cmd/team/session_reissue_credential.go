package team

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
	"github.com/amalitlab/amalit-cli/v2/internal/urlsec"
)

// cli#4628 slice 1 (amalit-server#8997, cor:agt:020:03): a person issues their own open worker session's LOST credential again.
//
// The credential is a bearer, answered ONCE. So this file is built around two things:
//
//   - the act is a person's own. The request carries the person's login, never a stored session credential: a refusal is printed
//     as the server sent it and nothing is retried under another identity. In a directory bound to a worker, or in a process that
//     runs as one, the command refuses BEFORE sending unless --as-person says that the person is acting (Victor's FIT on #4628),
//     so an agent in that worktree cannot replace its holder's credential without the holder saying so.
//   - the credential goes into the credential store (keepReissued) and nowhere else: not stdout, stderr, a log, an error text,
//     --json or an argument list, on the success path and on every failure path.

// reissueCredentialDTO is the stable --json shape. It carries no secret field.
type reissueCredentialDTO struct {
	SessionID          string `json:"sessionId"`
	WorkerID           string `json:"workerId,omitempty"`
	Server             string `json:"server,omitempty"`
	DryRun             bool   `json:"dryRun,omitempty"`
	CredentialReissued bool   `json:"credentialReissued"`
	CredentialKept     bool   `json:"credentialKept"`
	CredentialAccepted bool   `json:"credentialAccepted"`
}

const reissueExits = `Exit codes: 0 reissued and kept (or, with credentials not accepted, nothing to keep), 2 usage (a bound
directory or a worker's process without --as-person, no session named, no --yes without a terminal), 3 not signed in,
4 no such session of yours, 5 the credential ended for good (the reason is printed), 7 the answer did not arrive, 8 not
permitted (a worker session credential, an impersonation, a run and an App key are refused), 1 anything else, including a
credential that could not be kept.`

func newCmdSessionReissueCredential(f *cmdutil.Factory) *cobra.Command {
	var sessionID string
	var dryRun, yes, asPerson bool
	cmd := &cobra.Command{
		Use:   "reissue-credential [--session <id>] [--as-person] [--dry-run] [--yes]",
		Short: "Issue your own open worker session's lost credential again",
		Long: `Issue the session credential of one of your own open worker sessions again, because it was lost: the answer that
carried it never arrived, or the process that kept it no longer has it. The server rotates it in one step: the old credential
is refused from then on, and the new one is answered once. This command keeps it in the CLI's credential store (per session
and server, mode 0600, outside the worktree) and never prints it: not on stdout, not on stderr, not in --json. The next
command in the bound worktree, and a process the host starts for this session, reads it from there.

The session is --session <id>, else the one this worktree is bound to.

THIS IS A PERSON'S OWN ACT. It is sent with your own login, never with a worker session credential, and a refusal (a worker
session credential, an impersonation, a run or an App key is refused) is printed as the server sent it: nothing is retried
under another identity. In a directory bound to a worker, or in a process that runs as one, it is refused before anything is
sent unless you pass --as-person, which is your word that it is you acting (a statement, not a check); --yes does not replace
it. Rotating cuts off a process still using the old credential, so it asks first: on a terminal it confirms, otherwise it
needs --yes. --dry-run names the session and what would happen, and sends nothing.

A credential that cannot be reissued because it ended for good says why. If the worker must bind again, it says how (see
` + "`amalit team session start`" + `); if you no longer hold the worker, it says that and points to whoever manages the App.

` + reissueExits,
		Example: `  amalit team session reissue-credential --as-person --yes
  amalit team session reissue-credential --session <id> --dry-run`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if cmd.Flags().Changed("session") && strings.TrimSpace(sessionID) == "" {
				return exitcode.Newf(exitcode.Usage, "--session must name a session; omit it to use the one this worktree is bound to")
			}
			// Before anything is sent and before the target is read from the server.
			if err := requirePersonForCredential(cmd, f, asPerson); err != nil {
				return err
			}
			target := strings.TrimSpace(sessionID)
			if target == "" {
				b, err := readBindingOrNilWithApp(ctx, f)
				if errors.Is(err, errNoWorktree) {
					b, err = nil, nil
				}
				if err != nil {
					return err
				}
				if b != nil {
					target = strings.TrimSpace(b.SessionID)
				}
			}
			if target == "" {
				return exitcode.Newf(exitcode.Usage, "no session named: pass --session <id>, or run this in the worktree the session is bound to")
			}
			server, err := f.Server()
			if err != nil {
				return err
			}
			dto := reissueCredentialDTO{SessionID: target, Server: urlsec.Redact(server)}
			if dryRun {
				dto.DryRun = true
				return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
					_, err := fmt.Fprintf(w, "dry run: would reissue the credential of session %s on %s: the old credential would stop working, and the new one would be kept in the credential store, never shown. Nothing was sent.\n",
						output.SafeLine(target, 128), output.SafeLine(urlsec.Redact(server), 256))
					return err
				})
			}
			if err := cmdutil.Confirm(f.IOStreams, yes, fmt.Sprintf("Reissue the credential of session %s? The old one stops working", output.SafeLine(target, 128))); err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.ReissueSessionCredential(ctx, client, target)
			if err != nil {
				// A partial answer (data with errors) can carry the rotated credential: keeping it is the only chance, so it
				// is kept before the error is reported, and a credential that is not kept says to run the command again.
				if resp != nil && resp.ReissueSessionCredential != nil && resp.ReissueSessionCredential.Credential != nil {
					r := resp.ReissueSessionCredential
					wid, aid := "", ""
					if r.WorkerId != nil {
						wid = *r.WorkerId
					}
					if r.SessionWorker != nil {
						aid = r.SessionWorker.AppId
					}
					if _, kerr := keepReissued(f, server, r.Id, wid, aid, r.Credential, r.CredentialAccepted); kerr != nil {
						return kerr
					}
					return exitcode.Newf(exitcode.Error, "the server answered with an error after rotating the credential; the new one was kept for session %s and the old one no longer works", output.SafeLine(r.Id, 128))
				}
				return reissueRefusal(err)
			}
			if resp == nil || resp.ReissueSessionCredential == nil {
				return exitcode.Newf(exitcode.Error, "the server answered no session, so the outcome is not known: the old credential may already be refused. Run this command again (a second reissue is safe: it rotates again)")
			}
			r := resp.ReissueSessionCredential
			workerID, appID := "", ""
			if r.WorkerId != nil {
				workerID = *r.WorkerId
			}
			if r.SessionWorker != nil {
				appID = r.SessionWorker.AppId
			}
			kept, kerr := keepReissued(f, server, r.Id, workerID, appID, r.Credential, r.CredentialAccepted)
			if kerr != nil {
				return kerr
			}
			dto.SessionID, dto.WorkerID = r.Id, workerID
			dto.CredentialReissued = r.Credential != nil && strings.TrimSpace(*r.Credential) != ""
			dto.CredentialKept, dto.CredentialAccepted = kept, r.CredentialAccepted
			// On stderr, so --json and the text form both say it (a script reads the DTO, a person the line).
			switch {
			case kept && r.CredentialAccepted:
				fmt.Fprintf(f.IOStreams.ErrOut, "note: the credential of session %s was reissued and is kept for it, never shown; the old one no longer works\n", output.SafeLine(r.Id, 128))
			case kept:
				fmt.Fprintf(f.IOStreams.ErrOut, "note: the credential of session %s was reissued and is kept, but the server does not accept session credentials yet, so this session runs on your own token\n", output.SafeLine(r.Id, 128))
			default:
				fmt.Fprintln(f.IOStreams.ErrOut, "note: the server does not accept session credentials, so none was issued; this session runs on your own token")
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "session %s: credential reissued=%t kept=%t\n", output.SafeLine(r.Id, 128), dto.CredentialReissued, kept)
				return err
			})
		},
	}
	cmd.Flags().StringVar(&sessionID, "session", "", "the session whose credential to reissue (default: the one this worktree is bound to)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "say what would happen and send nothing")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt (required when not on a terminal)")
	cmd.Flags().BoolVar(&asPerson, "as-person", false, "say that you, the person, are acting (a statement, not a check), from a directory bound to a worker")
	return cmd
}

// requirePersonForCredential refuses, before anything is sent, a caller who is not a person acting as themselves for a
// credential reissue: an impersonation, a worker session credential or an App key as the token (Forbidden), and a directory
// bound to a worker, or a process that runs as one, without --as-person (Usage). The wording is this act's own; the rails are
// those of `team host consent` (requirePerson).
func requirePersonForCredential(cmd *cobra.Command, f *cmdutil.Factory, asPerson bool) error {
	token, source, err := f.Token()
	if err != nil {
		return err
	}
	if source == auth.SourceImpersonation {
		return exitcode.Newf(exitcode.Forbidden, "reissuing a session credential is a person's own act: it cannot be done while impersonating. Nothing was sent")
	}
	if strings.HasPrefix(token, sessioncred.Prefix) {
		return exitcode.Newf(exitcode.Forbidden, "reissuing a session credential is a person's own act: a worker session credential cannot do it, and the old credential never earns a new one. Nothing was sent")
	}
	if strings.HasPrefix(token, "hdr_app_") {
		return exitcode.Newf(exitcode.Forbidden, "reissuing a session credential is a person's own act: an App key cannot do it. Sign in as yourself (amalit auth login) and unset the App key. Nothing was sent")
	}
	b, err := readBindingOrNilWithApp(cmd.Context(), f)
	if errors.Is(err, errNoWorktree) {
		b, err = nil, nil
	}
	if err != nil {
		return err
	}
	// A rail, not a wall: unsetting the variables evades it, as passing --as-person does.
	inAgent := false
	for _, v := range append(AgentEnvMarks(), sessioncred.EnvCredential, sessioncred.EnvSession) {
		if os.Getenv(v) != "" {
			inAgent = true
		}
	}
	if ((b != nil && (b.WorkerID != "" || b.SessionID != "")) || inAgent) && !asPerson {
		return exitcode.Newf(exitcode.Usage, "this directory is bound to a worker (or this process runs as one), and reissuing a session credential is a person's own act: a worker must not replace its credential as its holder without the holder saying so. Nothing was sent. If it is you, the person, acting, run it again with --as-person")
	}
	return nil
}

// keepReissued is the ONE place a reissued credential is read: into the credential store (per server and session, 0600),
// nowhere else. Unlike a bind's keepSessionCredential it fails: a credential that was answered once and cannot be kept is lost
// again, and the caller must say so. Nothing here puts the credential in an error or a line.
func keepReissued(f *cmdutil.Factory, server, sessionID, workerID, appID string, credential *string, accepted bool) (kept bool, err error) {
	return keepCredential(f, server, sessionID, workerID, appID, credential, accepted, reissueAgainText)
}

// reissueAgainText is the recovery for a person's reissue: asking again is safe, it rotates again.
const reissueAgainText = "Run the command again (a second reissue is safe: it rotates again)"

// redeemRecoveryText is the recovery for a redeemed relaunch grant: the grant is spent and never sent again, so the person reissues.
const redeemRecoveryText = "The relaunch grant is spent and is not sent again: ask the person who holds the worker to run `amalit team session reissue-credential --as-person`"

// keepCredential is keepReissued with the recovery sentence its caller can truthfully give.
func keepCredential(f *cmdutil.Factory, server, sessionID, workerID, appID string, credential *string, accepted bool, recovery string) (kept bool, err error) {
	if credential == nil || strings.TrimSpace(*credential) == "" {
		if accepted {
			return false, exitcode.Newf(exitcode.Error, "the server said it accepts session credentials but answered none, so the outcome is not known: the old credential may already be refused. %s", recovery)
		}
		return false, nil // credentials are not accepted on this server: nothing to keep
	}
	secret := sessioncred.NewSecret(strings.TrimSpace(*credential))
	if !secret.Valid() {
		return false, exitcode.Newf(exitcode.Error, "the server answered a session credential in a form this CLI does not recognize, so it was not kept and is lost: the old credential no longer works. %s", recovery)
	}
	st, err := openSessionStore(f)
	if err == nil {
		st.Prune(server, time.Now().Add(-sessioncred.PruneAge))
		err = st.Save(sessioncred.Record{SessionID: sessionID, WorkerID: workerID, AppID: appID, Server: server, Accepted: accepted, Credential: secret})
	}
	if err != nil {
		return false, exitcode.Newf(exitcode.Error, "the new session credential could not be kept (%s) and is lost: the old credential no longer works. %s", sessioncred.Redact(err.Error(), secret), recovery)
	}
	return true, nil
}

// reissueRefusal maps a failed reissueSessionCredential to its exit code and text. It never names the credential, and a
// refusal is final: nothing is retried under another identity.
func reissueRefusal(err error) error {
	const again = " Run the command again if you want a credential: a second reissue is safe (it rotates again)."
	switch {
	case api.HasErrorCode(err, "CREDENTIAL_NOT_REISSUED"):
		reason, _ := api.ErrorCodeExtension(err, "CREDENTIAL_NOT_REISSUED", "reason")
		return api.WithServerCode(exitcode.Newf(exitcode.Conflict, "the credential cannot be issued again: %s", notReissuedText(strings.TrimSpace(reason))), err)
	case api.HasErrorCode(err, "SESSION_NOT_FOUND"):
		return api.WithServerCode(exitcode.Newf(exitcode.NotFound, "no open worker session of yours with that id (the id given is not shown)"), err)
	case api.IsFrameworkValidationOnlyFor(err, "reissueSessionCredential"):
		return exitcode.Newf(exitcode.Error, "this server does not have reissueSessionCredential yet")
	}
	mapped := api.MapErrorKeepingCode(err)
	switch code := exitcode.FromError(mapped); {
	case code == exitcode.Forbidden:
		return api.WithServerCode(exitcode.Newf(code, "reissueSessionCredential refused: not permitted. Only a person signed in as themselves may do this; a worker session credential, an impersonation, a run and an App key are refused. Nothing was retried under another identity"), err)
	case lostAnswer(code):
		return exitcode.Newf(code, "the answer did not arrive, so the outcome is not known: the old credential may already be refused.%s Cause: %s", again, failureClassHost(code))
	}
	return mapped
}

// notReissuedText is what to do about a credential that ended for good, by the server's reason.
func notReissuedText(reason string) string {
	r := output.SafeLine(reason, 64)
	switch reason {
	case "holder-may-not-hold", "hold-changed":
		return r + ": you no longer hold this worker, or may not hold it, so binding it again would be refused. Ask whoever manages the App"
	case "session-ended", "session-expired", "session-rebound", "session-dormant", "issued-before-switch-on":
		return r + ": bind the worker again with `amalit team session start --as <worker>`"
	case "worker-retired", "holder-deleted":
		return r + ": the worker or its holder is gone, so there is nothing to bind again. Ask whoever manages the App"
	case "host-launched":
		return r + ": a host-launched session is recovered by the host's relaunch grant, not by your login. Ask whoever runs the host"
	case "no-credential":
		return r + ": this session has no credential to issue again"
	case "":
		return "the server gave no reason"
	}
	return r
}
