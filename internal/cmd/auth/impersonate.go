package auth

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	authpkg "github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

type impersonateResult struct {
	Status    string `json:"status"`
	SessionID string `json:"sessionId,omitempty"`
	Target    string `json:"target,omitempty"`
	Org       string `json:"org,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

// newCmdImpersonate implements `amalit auth impersonate` — start or stop a
// read-only admin impersonation session (support/diagnostics). The returned
// short-TTL token is filed under a server-derived impersonation key and
// preferred by Factory.Token(), so every subsequent command runs read-only as
// the target until `--stop` (or the token expires).
func newCmdImpersonate(f *cmdutil.Factory) *cobra.Command {
	var org, reason string
	var stop, yes bool

	cmd := &cobra.Command{
		Use:   "impersonate (<user> --org <org> | --stop)",
		Short: "View Hadron read-only as another member of your org (admin support)",
		Long: `Start a read-only impersonation session as another member of an
organization you administer (ADMIN/OWNER), for support and diagnostics: you
see Hadron as they do, within that one org.

  Start:  amalit auth impersonate <user> --org <org> [--reason <text>]
  Stop:   amalit auth impersonate --stop        (no user, no --org)

<user> is a user id, handle, @handle or email; it must match exactly one user.
The CLI looks it up among the users you can see and sends the server the ID.
--org (required to start) is the org's id or URN, and the user must be a member.
You cannot impersonate yourself, and an ADMIN cannot impersonate an OWNER. Start
it from your own login: a worker-bound session, an App key, a run or another
impersonation is refused. It asks for confirmation on a terminal; pass --yes in a script. --reason is
recorded with the session for audit.

While it runs, every command on this server uses the impersonation session
instead of your own login: reads show the target's view, and any write is
refused. The session ends after an hour by default (the server can set 1 minute
to 24 hours; the start message prints the expiry) or when you run --stop,
and your own login is then used again; it is never changed. amalit auth whoami
shows "IMPERSONATED (read-only)" while one is active. Unset AMALIT_TOKEN first: it would
override the session, so starting one while it is set is refused.`,
		Example: `  amalit auth impersonate alice@acme.com --org hrn:org:acme.com --reason "ticket 4521"
  amalit auth whoami
  amalit auth impersonate --stop`,
		Args: func(cmd *cobra.Command, args []string) error {
			if stop {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if stop {
				return runStopImpersonation(cmd, f, store.Purge)
			}
			if org == "" {
				return exitcode.Newf(exitcode.Usage, "--org is required to start impersonation")
			}
			return runStartImpersonation(cmd, f, args[0], org, reason, yes)
		},
	}
	cmd.Flags().StringVar(&org, "org", "", "Organization to scope the session to (id or URN)")
	cmd.Flags().StringVar(&reason, "reason", "", "Optional support/diagnostic reason (audited)")
	cmd.Flags().BoolVar(&stop, "stop", false, "End the current impersonation session")
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip the confirmation prompt")
	return cmd
}

func runStartImpersonation(cmd *cobra.Command, f *cmdutil.Factory, userRef, org, reason string, yes bool) error {
	// AMALIT_TOKEN outranks the stored impersonation token in Factory.Token(),
	// so starting a session while it is exported would report a READ-ONLY
	// session that isn't: every later command would silently run with the
	// admin credential, mutations included. Refuse rather than mislead
	// (PR #345 review, P1).
	if os.Getenv(store.EnvToken) != "" {
		return exitcode.Newf(exitcode.Usage,
			"%s is set and takes precedence over an impersonation session — unset it before impersonating, "+
				"otherwise later commands would run as you, not the target", store.EnvToken)
	}

	// An impersonation session must not stack on another — Factory.Token()
	// would already be handing out the existing impersonation token.
	server, err := f.Server()
	if err != nil {
		return err
	}
	if existing, rerr := authpkg.ResolveImpersonationToken(f.TokenStore(), server); rerr != nil {
		return rerr
	} else if existing != "" {
		return exitcode.Newf(exitcode.Usage,
			"already impersonating — run `amalit auth impersonate --stop` first")
	}

	client, err := f.GraphQLClient()
	if err != nil {
		return err
	}
	// Resolve the target EXACTLY (a partial match is a usage error, not a
	// silent retarget) so the confirmation names precisely who will be viewed.
	user, found, err := cmdutil.ResolveUserExactly(cmd, client, userRef)
	if err != nil {
		return err
	}
	if !found {
		return exitcode.Newf(exitcode.NotFound, "no user matched (the ref given is not shown)")
	}
	if err := cmdutil.Confirm(f.IOStreams, yes,
		fmt.Sprintf("Start a read-only impersonation session as %s in org %s?",
			cmdutil.DescribeUser(user), org)); err != nil {
		return err
	}

	var reasonArg *string
	if reason != "" {
		reasonArg = &reason
	}
	resp, err := gen.StartImpersonation(cmd.Context(), client, org, user.Id, reasonArg)
	if err != nil {
		return api.MapError(err)
	}
	result := resp.StartImpersonation
	// File the token under the impersonation key (beside, not over, the admin's
	// own credential) so Factory.Token() prefers it until stop/expiry.
	impKey := authpkg.ImpersonationKey(server)
	if err := f.TokenStore().Set(impKey, result.Token); err != nil {
		return fmt.Errorf("storing the impersonation token: %w", err)
	}
	// Clear the key from the OTHER backend (the auth login precedent): if
	// keychain availability flips between runs, a stale copy left in the
	// backend we didn't write could resurrect a dead session. Non-fatal — the
	// token we just wrote is the live one either way.
	if err := store.ClearExcept(f.TokenStore(), impKey); err != nil {
		fmt.Fprintf(f.IOStreams.ErrOut,
			"warning: could not clear a stale impersonation token from the other credential store: %v\n", err)
	}

	targetLabel := user.Id
	if result.Session != nil && result.Session.TargetUser != nil {
		targetLabel = cmdutil.DescribeUser(user)
	}
	orgLabel := org
	if result.Session != nil && result.Session.Organization != nil {
		orgLabel = result.Session.Organization.Name
	}
	dto := impersonateResult{Status: "started"}
	if result.Session != nil {
		dto.SessionID = result.Session.Id
		dto.ExpiresAt = result.Session.ExpiresAt
	}
	dto.Target = targetLabel
	dto.Org = orgLabel
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		_, err := fmt.Fprintf(w,
			"Impersonating %s in %s (read-only). Expires %s.\nRun `amalit auth impersonate --stop` to end.\n",
			targetLabel, orgLabel, dto.ExpiresAt)
		return err
	})
}

// runStopImpersonation ends the stored impersonation sessions; purge removes a
// key from every store backend (store.Purge; a test passes its own).
func runStopImpersonation(cmd *cobra.Command, f *cmdutil.Factory, purge func(string) (bool, error)) error {
	server, err := f.Server()
	if err != nil {
		return err
	}
	// Read every key the session may sit under (an https server also reads the
	// old scheme-less key, cli#4481).
	keys := authpkg.ImpersonationKeys(server)
	var stored []string
	var readErr error
	for _, key := range keys {
		t, err := f.TokenStore().Get(key)
		// Distinguish "nothing filed" from "the store is unreadable" — reporting a
		// corrupt auth.json as "no active session" would leave a live session the
		// user believes is stopped (PR #345 review). An unreadable key does not
		// stop the others: every session that was read is still stopped and
		// purged below, and the read error is returned at the end (cli#4488).
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			readErr = errors.Join(readErr, fmt.Errorf("reading the stored impersonation token: %w", err))
			continue
		}
		if t != "" {
			stored = append(stored, t)
		}
	}
	if len(stored) == 0 && readErr != nil {
		return readErr
	}
	if len(stored) == 0 {
		dto := impersonateResult{Status: "no_active_session"}
		return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
			_, err := fmt.Fprintln(w, "No active impersonation session.")
			return err
		})
	}

	// Best-effort server-side stop of every live session found (the session row
	// is the revocation source of truth; an expired token just means the session
	// already lapsed). An older CLI's session under the old key and a newer one
	// under the new key are two sessions, so each is stopped (cli#4486). Each
	// stop is sent with that session's own token, which ends that session.
	// Either way we clear the local tokens below.
	for _, token := range pickStopTokens(stored) {
		client, err := api.NewClient(server, token, f.HTTPClient, api.WithCredentialSent(f.Credentials(), api.CredentialImpersonation))
		if err != nil {
			fmt.Fprintf(f.IOStreams.ErrOut,
				"warning: could not stop the session on the server (%v); it will lapse by TTL\n", err)
			continue
		}
		if _, err := gen.StopImpersonation(cmd.Context(), client, nil); err != nil {
			fmt.Fprintf(f.IOStreams.ErrOut,
				"warning: server stop failed (%v); the session will lapse by TTL\n", api.MapError(err))
		}
	}
	// Purge from EVERY backend, not just the one resolved now — the same
	// cross-backend rule `auth logout` follows. Deleting only the selected
	// store can leave a live token that reappears when availability flips.
	// Every key goes, even past a failure on one (cli#4481).
	if _, err := purgeTokenKeys(keys, purge); err != nil {
		return errors.Join(readErr, fmt.Errorf("clearing the impersonation token: %w", err))
	}
	if readErr != nil {
		return readErr
	}

	dto := impersonateResult{Status: "stopped"}
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		_, err := fmt.Fprintln(w, "Impersonation ended — restored your own session.")
		return err
	})
}

// pickStopTokens returns the stored tokens that need a server-side stop: the
// live ones, in the order read, each once (one session filed under both keys is
// one session). An expired or malformed token gets none: its session has lapsed.
func pickStopTokens(stored []string) []string {
	out := []string{}
	for _, t := range stored {
		if authpkg.ImpersonationTokenLive(t) && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
