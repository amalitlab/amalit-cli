package auth

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/urlsec"
)

func newCmdLogout(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Remove the stored credential for the current server",
		Long: `Sign out of the current server on this machine: delete the login stored for it
(from the keychain and from ~/.config/amalit/auth.json) and end any
impersonation session filed for it. Other servers' logins are kept.

Logout is local. It does not revoke the token on the server: a personal token
you also copied elsewhere keeps working until you run amalit auth token revoke.
It cannot remove AMALIT_TOKEN either: while that variable is set, commands
keep using it, so unset it as well (unset AMALIT_TOKEN).

The browser's Hadron session is not signed out: the next amalit auth login
reuses it and lands on the same account. To log in as another account, sign
out of Hadron in the browser first, or use a private window.

Prints "✓ Logged out of <server>", or "no stored credential for <server>" when
there was nothing to remove (both exit 0). Check with amalit auth status.`,
		Example: `  amalit auth logout
  unset AMALIT_TOKEN; amalit auth logout; amalit auth status`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			server, err := f.Server()
			if err != nil {
				return err
			}
			// An active impersonation session must not survive logout: it is
			// filed under its own key, so purging only the credential key
			// would leave Factory.Token() still resolving it — "logged out"
			// while still authenticated as the target (PR #345 review).
			// Both keys go, even past a failure on the first (cli#4481), and a
			// failure here does not skip the credential keys below: every key is
			// tried and the failures are joined (cli#4486).
			impRemoved, impErr := purgeTokenKeys(auth.ImpersonationKeys(server), purgeKey)
			// Delete from EVERY backend, not just the one Resolve() picks now:
			// a token written to the plaintext file on a headless box would
			// otherwise survive a logout that resolves to the keychain, and
			// vice-versa (#116).
			// An https server's old host-only key goes too, or the fallback read
			// would sign the user in again (cli#4451).
			keyRemoved, purgeErr := purgeTokenKeys(auth.TokenKeys(server), purgeKey)
			if err := errors.Join(impErr, purgeErr); err != nil {
				return err
			}
			removed := impRemoved || keyRemoved
			if !removed {
				dto := map[string]string{"server": urlsec.Redact(server), "status": "no_stored_credential"}
				return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
					_, err := fmt.Fprintf(w, "no stored credential for %s\n", urlsec.Redact(server))
					return err
				})
			}
			dto := map[string]string{"server": urlsec.Redact(server), "status": "logged_out"}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ Logged out of %s\n", urlsec.Redact(server))
				return err
			})
		},
	}
}

// purgeTokenKeys purges every key, in order, and reports whether any held a
// credential. It tries every key even after one fails, and joins the failures:
// a failure on the new key must not leave the old one signed in (cli#4462).
func purgeTokenKeys(keys []string, purge func(string) (bool, error)) (removed bool, err error) {
	for _, key := range keys {
		gone, perr := purge(key)
		removed = removed || gone
		err = errors.Join(err, perr)
	}
	return removed, err
}

// purgeKey removes a key from every store backend. It is the one test hook for
// the purges of logout and impersonate --stop; tests that replace it must not
// run in parallel.
var purgeKey = store.Purge
