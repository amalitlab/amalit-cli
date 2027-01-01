package user

import (
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// codePasskeyStateChanged is the server's answer (amalit-server#9754) when the account's passkeys changed while a
// confirmable act was running: nothing is deleted or staged, and the same call sent again is judged afresh.
const codePasskeyStateChanged = "PASSKEY_STATE_CHANGED"

// userDeleteDTO is the stable --json shape for `user delete`. user is the
// ref the caller named, or null for the caller's own account.
type userDeleteDTO struct {
	Deleted bool    `json:"deleted"`
	User    *string `json:"user"`
}

// newCmdDelete builds `amalit user delete [--user <ref>] [--reason <text>]
// --yes` over deleteUser (#1344). Who may delete whom is the server's rule
// (cor:api:240:01): the CLI sends the ref and the reason and maps whatever the
// server answers. In particular it never says whether a named user exists — a
// caller who may not name a target gets the server's one FORBIDDEN either way.
func newCmdDelete(f *cmdutil.Factory) *cobra.Command {
	var userRef, reason string
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete [--user <user>] [--reason <text>]",
		Short: "Delete your own account, or (platform admin) another user's",
		Long: `Since server 0.132.0 the server deletes an account only for a person on a
recent portal sign-in, so from the CLI this command answers with a pointer and
deletes nothing: delete your own account from the account page in the portal
after signing in again. It exits 8 with the server code FRESH_SIGN_IN_REQUIRED
in --json's serverCode. Naming a user with --user needs the same fresh portal
sign-in by the admin: delete another account on the admin user page in the
portal, /app/user/<id>; your own stays on the account page, /app/account. A
person with no passkey is not asked to register one to delete their own
account: the recent sign-in is enough, and a person with a passkey still
confirms with it. A server older than 0.132.0 still deletes as described below.

Delete a user account for good. With no --user it deletes YOUR OWN account,
which needs no role. A platform admin may name another account with --user
(a user id, handle, @handle or hrn:user:<handle>). Everyone else who names a
target gets the same refusal (exit 8) whether or not that user exists.

This is irreversible erasure: your personal and user-owned memories, Apps and
Agents, sessions, provider connections, grants, shares and secrets are erased,
API keys are revoked, and the account can no longer sign in. The server keeps a
scrubbed record for audit and billing. An organization where you are the only
OWNER but others remain blocks the deletion (server code SOLE_ORG_OWNER,
nothing is deleted): transfer ownership first. Needs a user login; an App or
agent key is refused.

--reason (1-500 characters) is required by the server when you name another
user, and optional for your own account. It asks for confirmation on a
terminal; in a script or agent pass --yes, or it refuses with exit 2.

After deleting your own account, your stored sign-in no longer works: run
amalit auth logout to clear it. --json prints {"deleted": true, "user": <the
--user you named, or null for your own account>}.

Where the server's passkey confirmation is on, nothing is deleted in the call:
the command prints a link and says it is pending, reports no deletion and
exits 5. Open the link and approve with your passkey; amalit never completes
it. With no passkey registered it says to register one first (exit 8) when you
name another user with --user; deleting your own account asks no passkey of a
person who has none. A worker session, an App key, a run or an impersonation cannot confirm: the
server refuses with PASSKEY_CONFIRMATION_UNAVAILABLE and its reason, nothing
is staged and no link is offered (exit 8). A pending
act carries serverCode, requestId and ceremonyUrl;
PASSKEY_CONFIRMATION_UNAVAILABLE carries serverCode and, if sent, reason.
A confirmation-required refusal with no request id exits 2 (an older
server answers a caller who can never confirm this way). PASSKEY_COOLING_OFF
exits 8 and ACT_CONFIRMATION_LIMIT exits 5; nothing is staged for either.

PASSKEY_STATE_CHANGED means your passkeys changed while the request was running
and nothing was deleted or staged: for your own account the command says so on
stderr and sends the same request once more, without asking again, and treats
the answer as a first call's. A second PASSKEY_STATE_CHANGED is reported (exit 1,
serverCode in --json) and nothing more is sent. With --user it is never retried.`,
		Example: `  amalit user delete --yes                                   # your own account
  amalit user delete --user @old-handle --reason "GDPR erasure request" --yes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			named := cmd.Flags().Changed("user")
			if named && blankAsServerTrims(userRef) {
				return exitcode.Newf(exitcode.Usage, "--user needs a user id, handle or hrn:user:<handle>; omit it to delete your own account")
			}
			if cmd.Flags().Changed("reason") && reason == "" {
				return exitcode.Newf(exitcode.Usage, "--reason is empty; give 1-500 characters or omit it")
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			what := "your account"
			deletingWhat := "deleting your account"
			var refArg, reasonArg *string
			var shown *string
			if named {
				what = "account " + userRef
				deletingWhat = "deleting the named account" // the typed ref is not echoed (cli#3114)
				refArg = &userRef
				shown = &userRef
			}
			if cmd.Flags().Changed("reason") {
				reasonArg = &reason
			}
			if err := cmdutil.ConfirmDeletion(f.IOStreams, yes, what); err != nil {
				return err
			}
			resp, err := gen.DeleteUser(cmd.Context(), client, reasonArg, refArg)
			// cli#4746 (amalit-server#9754): PASSKEY_STATE_CHANGED says the account's passkeys changed while the request was
			// running and that nothing was deleted or staged; the same request sent again is judged afresh. So it is sent
			// once more, for the caller's own account only (the server answers the code only for that), keyed on the code
			// alone at the root of the answer. The person is not asked again; the answer of the second call goes through the
			// path below exactly as a first call's would (a pending passkey act, FRESH_SIGN_IN_REQUIRED, PASSKEY_COOLING_OFF).
			if err != nil && !named && api.OnlyErrorCodesAtRoot(err, codePasskeyStateChanged) {
				fmt.Fprintln(f.IOStreams.ErrOut, "your passkeys changed while the request was running; nothing was deleted; sending the same request once more.")
				resp, err = gen.DeleteUser(cmd.Context(), client, reasonArg, refArg)
				if err != nil && api.OnlyErrorCodesAtRoot(err, codePasskeyStateChanged) {
					return api.WithServerCode(exitcode.Newf(exitcode.Error, "your passkeys changed again while the request was running; nothing was deleted and nothing more was sent: run the command again"), err)
				}
			}
			if err != nil {
				if api.OnlyErrorCodesAtRoot(err, "FRESH_SIGN_IN_REQUIRED") {
					return freshSignInPointer(err, named)
				}
				return cmdutil.ConfirmableActError(err, deletingWhat, "Nothing is deleted until you complete it.", keepCodeIfWholeAnswer)
			}
			if resp == nil || !resp.DeleteUser {
				return exitcode.Newf(exitcode.Error, "server did not confirm the deletion")
			}
			dto := userDeleteDTO{Deleted: true, User: shown}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if !named {
					_, err := fmt.Fprintln(w, "✓ Deleted your account. Your sign-in no longer works: run amalit auth logout to clear it.")
					return err
				}
				_, err := fmt.Fprintf(w, "✓ Deleted account %s\n", output.SafeCell(userRef))
				return err
			})
		},
	}
	cmd.Flags().StringVar(&userRef, "user", "", "the account to delete (platform admin); omit for your own")
	cmd.Flags().StringVar(&reason, "reason", "", "why (1-500 characters); required by the server when naming another user")
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	return cmd
}

// freshSignInPointer answers the server's FRESH_SIGN_IN_REQUIRED (cli#4489, server 0.132.0): deleting an account needs a
// person on a portal sign-in at most ten minutes old, which an API key or a CLI token never is. The command stays as a pointer:
// one plain line naming where it is done, never the raw error. The admin path (--user) is the portal's admin user page,
// /app/user/<id> (amalit-portal#3646, delivered by #3721; cli#4492); your own account stays on /app/account. The server's code stays in --json's serverCode.
func freshSignInPointer(raw error, named bool) error {
	msg := "account deletion needs a fresh sign-in in the portal (a recent one), so it cannot be done from the CLI: sign in to the portal again and delete your account from the account page in the portal. Nothing was deleted."
	if named {
		msg = "deleting an account by naming it with --user needs a fresh sign-in in the portal by the admin (a recent one), so it cannot be done from the CLI: sign in to the portal again and delete that account on the admin user page, /app/user/<id>. To delete your own account, omit --user and use the account page in the portal, /app/account. Nothing was deleted."
	}
	return api.WithServerCode(exitcode.Newf(exitcode.Forbidden, "%s", msg), raw)
}

// blankAsServerTrims reports whether ref is empty after the server's
// JavaScript String.trim(), which also strips U+FEFF (Go's TrimSpace keeps it).
// The server reads such a ref as "no target" and selects the caller's own
// account, so it must be refused here rather than sent as a named deletion.
func blankAsServerTrims(ref string) bool {
	return strings.TrimFunc(ref, func(r rune) bool { return unicode.IsSpace(r) || r == '\uFEFF' }) == ""
}

// keepCodeIfWholeAnswer maps err and keeps the server's code for --json's serverCode only when every error of the answer
// carries that one code (SOLE_ORG_OWNER, FORBIDDEN, ...). A code that rides beside a generic error proves nothing about
// what the server did, and "the write may have been applied" would contradict a "do not retry" code (cli#4354).
func keepCodeIfWholeAnswer(err error) error {
	// A non-200 envelope is one HTTP refusal, not a mixed GraphQL answer: it keeps its code as before.
	if code := api.ServerCodeOf(err); code != "" && (api.OnlyErrorCodes(err, code) || api.FromNon200Envelope(err)) {
		return api.MapErrorKeepingCode(err)
	}
	return api.MapError(err)
}
