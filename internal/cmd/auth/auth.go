// Package auth implements `amalit auth ...`.
package auth

import (
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
)

func NewCmdAuth(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth <command>",
		Short: "Sign in to Hadron and inspect credentials",
		Long: `Sign in to a Hadron server, check who you are signed in as, and manage the
credentials the CLI uses. Everything here applies to the current server: the
default one, or the one --server names.

  Sign in:            amalit auth login   (then: amalit auth status)
  Who am I:           amalit auth whoami
  Sign out:           amalit auth logout
  Automation / CI:    amalit auth token create, then AMALIT_TOKEN or
                      amalit auth login --with-token
  Your grants:        amalit auth grants (across Apps, as the person)
  Your sign-ins:      amalit auth sign-ins (Apple, GitHub, Google connected)
  Your passkeys:      amalit auth passkey list, and
                      amalit auth passkey revoke-page (where to remove one)
  Support (admins):   amalit auth impersonate <user> --org <org>, and
                      amalit auth impersonate --stop

Which credential a command uses, in order: the AMALIT_TOKEN environment
variable, then a live impersonation session, then the login stored for the
server (OS keychain, or ~/.config/amalit/auth.json without one).`,
	}
	cmd.AddCommand(newCmdLogin(f))
	cmd.AddCommand(newCmdLogout(f))
	cmd.AddCommand(newCmdWhoami(f))
	cmd.AddCommand(newCmdGrants(f))
	cmd.AddCommand(newCmdStatus(f))
	cmd.AddCommand(newCmdToken(f))
	cmd.AddCommand(newCmdPasskey(f))
	cmd.AddCommand(newCmdSignIns(f))
	cmd.AddCommand(newCmdImpersonate(f))
	return cmd
}
