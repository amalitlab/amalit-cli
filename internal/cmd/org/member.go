package org

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

func newCmdMember(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "member <command>",
		Aliases: []string{"members"},
		Short:   "Manage an organization's members",
		Long: `See and change who belongs to an organization, and with which role.

member add puts an existing user in the org at once, with no invitation and
no notification. To bring in someone by a link they accept themselves, use
amalit org invite create. Adding, changing and removing members needs ADMIN or
OWNER in the org, with one exception: giving the OWNER role, or changing or
removing an OWNER, needs an OWNER (or a platform admin); an ADMIN manages
ADMINs and below. Roles, highest first: OWNER, ADMIN, CONTRIBUTOR, READER.`,
		Example: `  amalit org member list acme.com
  amalit org member add acme.com --user alice@acme.com --role CONTRIBUTOR`,
	}
	cmd.AddCommand(newCmdMemberLs(f))
	cmd.AddCommand(newCmdMemberAdd(f))
	cmd.AddCommand(newCmdMemberSetRole(f))
	cmd.AddCommand(newCmdMemberRm(f))
	return cmd
}

func newCmdMemberLs(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "list <org>",
		Aliases: []string{"ls"},
		Short:   "List an organization's members",
		Long: `List every member of an organization (the whole list, not a page). You
must be a member yourself, or a platform admin. <org> is its id, URN or root.

The table shows USER ID, NAME, EMAIL and ROLE. ROLE is filled in only for your
own row, unless you are an ADMIN or OWNER of the org or a platform admin.
--json gives an array of {id, role, canInvite, user}; the user id is what
member set-role and member rm take.`,
		Example: `  amalit org member list acme.com
  amalit org member list hrn:org:acme.com --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.OrgMembers(cmd.Context(), client, args[0])
			if err != nil {
				return api.MapError(err)
			}
			if resp.Organization == nil {
				return exitcode.Newf(exitcode.NotFound, "organization not found (the ref given is not shown)")
			}
			members := make([]memberDTO, 0, len(resp.Organization.Members))
			for _, m := range resp.Organization.Members {
				if m == nil || m.User == nil {
					continue
				}
				ci := m.CanInvite
				members = append(members, memberDTO{
					ID:        m.Id,
					Role:      roleString(m.Role),
					CanInvite: &ci,
					User:      userDTOFromFields(m.User.UserFields),
				})
			}
			return output.Write(f.IOStreams, f.JSON, members, func(w io.Writer) error {
				t := output.NewTable(w, "USER ID", "NAME", "EMAIL", "ROLE")
				for _, m := range members {
					t.Row(output.SafeCell(m.User.ID), output.SafeCell(orDash(m.User.Name)), output.SafeCell(orDash(m.User.Email)), output.SafeCell(m.Role))
				}
				return t.Flush()
			})
		},
	}
}

func newCmdMemberAdd(f *cmdutil.Factory) *cobra.Command {
	var user, role string
	cmd := &cobra.Command{
		Use:   "add <org> --user <user> --role <role>",
		Short: "Add a user to an organization",
		Long: `Add an existing user to an organization with a role, at once. No invitation
is created and no message is sent. Needs ADMIN or OWNER in the org; adding
someone as OWNER needs an OWNER (or a platform admin), and an ADMIN is
refused (exit 8).

<org> is the org's id, URN or root. --user is the user's id, email, handle or
hrn:user:<handle> (amalit user search finds them). Someone removed earlier is
reinstated. A user who is already a member is refused: use member set-role to
change their role.

Adding someone as OWNER: where the server's passkey confirmation is on, they
are not added in the call. The command prints a link and says it is pending
and exits 5; open the link and approve with your passkey (amalit never
completes it). With no passkey registered it says to register one first (exit
8); a worker session, an App key, a run or an impersonation cannot confirm:
the server refuses with PASSKEY_CONFIRMATION_UNAVAILABLE and its reason,
nothing is staged and no link is offered (exit 8). A
pending act carries serverCode, requestId and ceremonyUrl;
PASSKEY_CONFIRMATION_UNAVAILABLE carries serverCode and, if sent, reason.
A confirmation-required refusal with no request id exits 2 (an older
server answers a caller who can never confirm this way). PASSKEY_COOLING_OFF
exits 8 and ACT_CONFIRMATION_LIMIT exits 5; nothing is staged for either. Any
other role is added in the call, as before.`,
		Example: `  amalit user search alice
  amalit org member add acme.com --user alice@acme.com --role CONTRIBUTOR`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := parseRole(role)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.AddOrgMember(cmd.Context(), client, args[0], user, r)
			if err != nil {
				return ownerGrantError(err, "adding the user to the organization as OWNER", "")
			}
			if resp.AddOrgMember == nil {
				return exitcode.Newf(exitcode.Error, "server returned no member")
			}
			return emitMember(f, "✓ added", resp.AddOrgMember.Id, roleString(resp.AddOrgMember.Role), resp.AddOrgMember.User.UserFields)
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "user id, email, handle or hrn:user URN (required)")
	cmd.Flags().StringVar(&role, "role", "", "role: OWNER, ADMIN, CONTRIBUTOR, or READER (required)")
	_ = cmd.MarkFlagRequired("user")
	_ = cmd.MarkFlagRequired("role")
	return cmd
}

func newCmdMemberSetRole(f *cmdutil.Factory) *cobra.Command {
	var user, role string
	cmd := &cobra.Command{
		Use:   "set-role <org> --user <user> --role <role>",
		Short: "Change a member's role",
		Long: `Replace a member's org role; the change applies at once and there is no
prompt. Needs ADMIN or OWNER in the org; promoting to OWNER, or changing an
OWNER's role, needs an OWNER (or a platform admin), and an ADMIN is refused
(exit 8), including when promoting themselves. The org's last OWNER cannot be
demoted. Demoting an ADMIN or OWNER to
CONTRIBUTOR or READER revokes the invitations they sent.

<org> is the org's id, URN or root; --user is the member's id, email, handle
or hrn:user:<handle> (see amalit org member list). Someone who is not a member
is refused: use member add.

Promoting to OWNER someone who is not one already: where the server's passkey
confirmation is on, the role is not changed in the call. The command prints a
link and says it is pending and exits 5; open the link and approve with your
passkey (amalit never completes it). With no passkey registered it says to
register one first (exit 8); a worker session, an App key, a run or an
impersonation cannot confirm: the server refuses with
PASSKEY_CONFIRMATION_UNAVAILABLE and its reason, nothing is staged and no link
is offered (exit 8). A pending act carries
serverCode, requestId and ceremonyUrl; PASSKEY_CONFIRMATION_UNAVAILABLE
carries serverCode and, if sent, reason.
A confirmation-required refusal with no request id exits 2 (an older
server answers a caller who can never confirm this way). PASSKEY_COOLING_OFF
exits 8 and ACT_CONFIRMATION_LIMIT exits 5; nothing is staged for either.
Any other role change is made in the call, as before.`,
		Example: `  amalit org member list acme.com
  amalit org member set-role acme.com --user alice@acme.com --role ADMIN`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := parseRole(role)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.UpdateOrgMember(cmd.Context(), client, args[0], user, r)
			if err != nil {
				return ownerGrantError(err, "making the member an OWNER of the organization", "")
			}
			if resp.UpdateOrgMember == nil {
				return exitcode.Newf(exitcode.Error, "server returned no member")
			}
			return emitMember(f, "✓ set", resp.UpdateOrgMember.Id, roleString(resp.UpdateOrgMember.Role), resp.UpdateOrgMember.User.UserFields)
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "member's user id, email, handle or hrn:user URN (required)")
	cmd.Flags().StringVar(&role, "role", "", "new role: OWNER, ADMIN, CONTRIBUTOR, or READER (required)")
	_ = cmd.MarkFlagRequired("user")
	_ = cmd.MarkFlagRequired("role")
	return cmd
}

func newCmdMemberRm(f *cmdutil.Factory) *cobra.Command {
	var user string
	var yes bool
	cmd := &cobra.Command{
		Use:     "rm <org> --user <user>",
		Aliases: []string{"remove"},
		Short:   "Remove a user from an organization",
		Long: `Remove a member from an organization. Any member may remove themselves,
whatever their role, except the org's last OWNER, which the server refuses
(exit 5). Removing someone else needs ADMIN or OWNER in the org; removing an
OWNER needs an OWNER (or a platform admin), and an ADMIN is refused (exit 8).

Removing yourself needs you to be signed in as yourself and a current member
of the org. A worker session, an impersonation session, an App key or an App
run is not you: it is judged like any other caller, so it needs ADMIN or OWNER
in the org to remove any member, and OWNER (or platform admin) to remove an
OWNER. So is someone who is no longer a member.

The member loses the access their membership gave them, at once. The
invitations they sent are revoked. App grants they hold in the org's Apps are
ended for good: re-adding them does not bring those back. Their organization
action grants (` + "`amalit grant`" + `) also stop applying, but apply again if they are
re-added while the grant is unrevoked and unexpired. Their content is not
touched. Removing someone already removed succeeds again, except for a former
OWNER: an ADMIN is refused there too.

<org> is the org's id, URN or root; --user is the member's id, email, handle
or hrn:user:<handle>. On a terminal it asks for confirmation; in a script or
agent pass --yes, or it refuses with exit 2.`,
		Example: `  amalit org member list acme.com
  amalit org member rm acme.com --user alice@acme.com
  amalit org member rm acme.com --user alice@acme.com --yes
  amalit org member rm acme.com --user me@acme.com --yes   # leave the org yourself`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			if err := cmdutil.ConfirmDeletion(f.IOStreams, yes, "member "+user+" from organization "+args[0]); err != nil {
				return err
			}
			if _, err := gen.RemoveOrgMember(cmd.Context(), client, args[0], user); err != nil {
				return cmdutil.OrgOwnerRoleForbiddenGuidance(err)
			}
			dto := map[string]string{"org": args[0], "user": user, "status": "removed"}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ removed %s from organization %s\n", user, args[0])
				return err
			})
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "member's user id, email, handle or hrn:user URN (required)")
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	_ = cmd.MarkFlagRequired("user")
	return cmd
}

// roleString renders a nullable OrgMember.role (#384 field-level visibility:
// the server nulls it when the viewer isn't an org ADMIN/OWNER). An empty
// string keeps the --json Role field's type stable.
func roleString(r *gen.Role) string {
	if r == nil {
		return ""
	}
	return string(*r)
}

// emitMember renders an add/set-role result (the OrgMember projection lacks
// canInvite, so the DTO leaves it null here).
func emitMember(f *cmdutil.Factory, verb, memberID, role string, user gen.UserFields) error {
	dto := memberDTO{ID: memberID, Role: role, User: userDTOFromFields(user)}
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		label := dto.User.ID
		switch {
		case dto.User.Email != nil && *dto.User.Email != "":
			label = *dto.User.Email
		case dto.User.Name != nil && *dto.User.Name != "":
			label = *dto.User.Name
		}
		_, err := fmt.Fprintf(w, "%s %s as %s\n", verb, label, role)
		return err
	})
}

// ownerGrantError maps the error of a door that grants the OWNER role (member add, member set-role, invite create). A
// passkey confirmation answer (cli#3936) is told as pending; any other refusal keeps the owner-role guidance it had.
// Only a grant of OWNER can be staged, so the server never answers these for another role.
func ownerGrantError(err error, what, after string) error {
	return cmdutil.ConfirmableActError(err, what, after, cmdutil.OrgOwnerRoleForbiddenGuidance)
}
