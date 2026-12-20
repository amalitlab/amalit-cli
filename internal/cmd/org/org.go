package org

import (
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
)

// NewCmdOrg builds the `amalit org` command group.
func NewCmdOrg(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "org <command>",
		Aliases: []string{"orgs", "organization"},
		Short:   "Work with organizations and their members",
		Long: `Create organizations, manage who belongs to them, and choose the one you
work in.

Typical flow:
  amalit org create --name Acme --urn acme.com     you become its OWNER
  amalit org invite create ...  or  amalit org member add ...
  amalit org use acme.com                          make it your active org

Commands that act on one org take it as an argument or --org (an id, URN or
root such as acme.com); only searches under --scope global use the active org.
Org roles, highest first: OWNER, ADMIN, CONTRIBUTOR, READER. Managing members
and invitations needs ADMIN or OWNER.`,
		Example: `  amalit org list --mine
  amalit org member list acme.com`,
	}
	cmd.AddCommand(newCmdLs(f))
	cmd.AddCommand(newCmdCreate(f))
	cmd.AddCommand(newCmdGet(f))
	cmd.AddCommand(newCmdPublic(f))
	cmd.AddCommand(newCmdUpdate(f))
	cmd.AddCommand(newCmdRm(f))
	cmd.AddCommand(newCmdMember(f))
	cmd.AddCommand(newCmdInvite(f))
	cmd.AddCommand(newCmdResendSender(f))
	cmd.AddCommand(newCmdSetActive(f))
	cmd.AddCommand(newCmdSigning(f))
	cmd.AddCommand(newCmdGithub(f))
	return cmd
}
