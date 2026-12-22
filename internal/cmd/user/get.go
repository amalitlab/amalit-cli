package user

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// userOrganizationDTO and userMembershipDTO are the --json shape of one organization membership: the
// organization (id, URN, name) and the person's role in it, as the server's UserOrganizationMembership.
type userOrganizationDTO struct {
	ID   string `json:"id"`
	URN  string `json:"urn"`
	Name string `json:"name"`
}

type userMembershipDTO struct {
	Organization userOrganizationDTO `json:"organization"`
	Role         string              `json:"role"`
}

// userDetailDTO is the --json shape of `user get`: every key of the shared user record, unchanged, plus
// the person's organization memberships (hadron-cli#3921). It embeds userDTO rather than adding the array to
// it, because userDTO is also the shape of user search, set-roles, merge and profile set: those never asked
// for the list, and an always-empty array there would read as "this person has none". The array is `[]`
// exactly as the server answered it, never a "none" string: the server answers `[]` both for a person with no
// organizations and for a list the caller may not see (cor:acl:070:01), and a script applies the visibility
// rule itself.
type userDetailDTO struct {
	userDTO
	OrganizationMemberships []userMembershipDTO `json:"organizationMemberships"`
	// OrganizationMembershipsWithheld is the server's own word that the list was hidden from this caller, so
	// `[]` with false is a person with no organizations and `[]` with true says nothing about them
	// (hadron-cli#4182). A pointer: a server that predates the flag does not say, and the key is then absent
	// rather than a guess presented as the server's answer.
	OrganizationMembershipsWithheld *bool `json:"organizationMembershipsWithheld,omitempty"`
}

// membershipsVisible is the FALLBACK for a server that does not offer organizationMembershipsWithheld: it
// infers from who is asking whether an EMPTY organizationMemberships answer means "has none". The server
// shows the list to the person acting as themselves and to a platform ADMIN or OWNER, and answers an empty list
// to everyone else, and to every caller under impersonation or an App key, so for them an empty answer says
// nothing about the person. Only the two visible cases may say "none" (#3921 delta 1).
func membershipsVisible(targetID string, me *gen.UserOrganizationMembershipsMeUser, impersonating bool) bool {
	if me == nil || impersonating {
		return false
	}
	if me.Id == targetID {
		return true
	}
	for _, r := range me.Roles {
		if (r == gen.RoleAdmin) || (r == gen.RoleOwner) {
			return true
		}
	}
	return false
}

// membershipsRead is the list of a person's organizations as the server answered it.
type membershipsRead struct{ rows []userMembershipDTO }

// withheldState is whether the list was hidden from the caller. server is the server's own flag
// (organizationMembershipsWithheld), nil when the server predates it; hidden is the decision the text uses:
// the server's word when it gave one, else the inference of membershipsVisible.
type withheldState struct {
	server *bool
	hidden bool
}

// readOrganizationMemberships reads a user's organization list and whether the server withheld it. It asks the
// server first (UserOrganizationMembershipsWithheld): the flag decides. A server that predates the flag refuses
// that document by validation naming only that field; then, and only then, the command falls back to the
// older read and infers from who is asking (membershipsVisible), as before hadron-server#7504. Any other error,
// including another validation refusal, is the user's error and is never read as an old server. A server older
// than the list itself exits 2 as it always did (hadron-cli#3921, #4182).
func readOrganizationMemberships(ctx context.Context, client graphql.Client, userID string) (membershipsRead, withheldState, error) {
	resp, err := gen.UserOrganizationMembershipsWithheld(ctx, client, userID)
	if err == nil {
		if resp == nil || resp.User == nil {
			return membershipsRead{}, withheldState{}, exitcode.Newf(exitcode.NotFound, "user not found (the ref given is not shown)")
		}
		flag := resp.User.OrganizationMembershipsWithheld
		rows := mapMemberships[orgOfWithheld](resp.User.OrganizationMemberships)
		return membershipsRead{rows: rows}, withheldState{server: &flag, hidden: flag}, nil
	}
	if !api.IsUserOrganizationMembershipsWithheldUnsupported(err) {
		if refusal, ok := unsupportedMembershipsRefusal(err); ok {
			return membershipsRead{}, withheldState{}, refusal
		}
		return membershipsRead{}, withheldState{}, api.MapError(err)
	}
	// The second request is deliberate: it is made only against a server that predates the flag, so the
	// extra round trip is the price of reading the list there at all (hadron-cli#4182).
	old, err := gen.UserOrganizationMemberships(ctx, client, userID)
	if err != nil {
		if refusal, ok := unsupportedMembershipsRefusal(err); ok {
			return membershipsRead{}, withheldState{}, refusal
		}
		return membershipsRead{}, withheldState{}, api.MapError(err)
	}
	if old == nil || old.User == nil {
		return membershipsRead{}, withheldState{}, exitcode.Newf(exitcode.NotFound, "user not found (the ref given is not shown)")
	}
	rows := mapMemberships[orgOfOld](old.User.OrganizationMemberships)
	impersonating := old.AuthContext != nil && old.AuthContext.Impersonation != nil
	return membershipsRead{rows: rows}, withheldState{hidden: !membershipsVisible(userID, old.Me, impersonating)}, nil
}

// unsupportedMembershipsRefusal is the exit-2 answer for a server older than the list itself, and false for any
// other error, which the caller maps as it always did.
func unsupportedMembershipsRefusal(err error) (error, bool) {
	if !api.IsUserOrganizationMembershipsUnsupported(err) {
		return nil, false
	}
	return exitcode.Newf(exitcode.Usage, "this server does not list organization memberships yet (it needs server %s or later); nothing was read", api.UserOrganizationMembershipsServerFloor), true
}

// The two reads select the same rows under different generated names, so one mapper serves both through their getters.
type (
	orgOfWithheld = gen.UserOrganizationMembershipsWithheldUserOrganizationMembershipsUserOrganizationMembershipOrganization
	orgOfOld      = gen.UserOrganizationMembershipsUserOrganizationMembershipsUserOrganizationMembershipOrganization
)

type membershipOrg[O any] interface {
	*O
	GetId() string
	GetUrn() string
	GetName() string
}

type membershipRow[O any] interface {
	GetRole() gen.Role
	GetOrganization() *O
}

// mapMemberships maps the server's rows to the DTO, skipping a null row and leaving the organization empty when
// the row names none. Never nil, so --json renders [] and not null.
func mapMemberships[O any, PO membershipOrg[O], M membershipRow[O]](ms []M) []userMembershipDTO {
	rows := []userMembershipDTO{}
	var null M // the nil pointer of the row type
	for _, m := range ms {
		if any(m) == any(null) {
			continue
		}
		d := userMembershipDTO{Role: string(m.GetRole())}
		if o := m.GetOrganization(); o != nil {
			po := PO(o)
			d.Organization = userOrganizationDTO{ID: po.GetId(), URN: po.GetUrn(), Name: po.GetName()}
		}
		rows = append(rows, d)
	}
	return rows
}

func newCmdGet(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <user>",
		Short: "Show a user and the organizations they belong to",
		Long: `Show one user: id, name, email, handle, GitHub username, identity provider,
platform roles and the organizations they belong to, each with their role there.

<user> is an id, handle, email or hrn:user:<handle>. A ref that matches more
than one user is refused (exit 2), never narrowed to one. A user the server does
not show you exits 4.

This only reads, and it is sent as you, with your own token: never as a worker
session, so a worker's worktree sees what you would.

The server shows the organization list to the person themselves and to a user with
the platform role ADMIN or OWNER (the roles amalit user set-roles changes), and
answers an empty list to everyone else. It also answers an empty list when the
request is an impersonation (a read-only token that acts as another user) or an App
key (a credential issued to an App rather than a person). The server says which it
is: when it offers organizationMembershipsWithheld, that flag decides. The line
reads "organizations: none" when the list was shown and is empty, and
"organizations: not shown to you" when the server withheld it, which is not "has
none". (Not a dash: on this screen a dash already means a field the user simply has
no value for.) A server without the flag is read as before: the line says "none"
only where you may see the list, that is when <user> is you or you hold platform
ADMIN or OWNER and the request is not an impersonation.

--json is the user record's keys plus organizationMemberships: an array of
{organization: {id, urn, name}, role}, exactly as the server answered, [] when it
answered none, and organizationMembershipsWithheld: true when the server hid the
list, false when it showed it (so [] with false is a person with no organizations).
A server without the flag leaves organizationMembershipsWithheld out: that is not
a false. The array never carries the word "none".

Needs server ` + api.UserOrganizationMembershipsServerFloor + ` or later; an older server refuses
the read (exit 2) and nothing is printed.`,
		Example: `  amalit user get ada
  amalit user get hrn:user:ada --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimSpace(args[0])
			if ref == "" {
				return exitcode.Newf(exitcode.Usage, "user must not be empty")
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			// Resolve the ref exactly (a partial match is a usage error, not a silent retarget), then read the
			// list by the resolved id in an operation of its own, so the shared UserFields fragment never asks for it.
			fields, _, err := cmdutil.ResolveUserExactly(cmd, client, ref)
			if err != nil {
				return err
			}
			memberships, withheld, err := readOrganizationMemberships(cmd.Context(), client, fields.Id)
			if err != nil {
				return err
			}
			dto := userDetailDTO{userDTO: userDTOFromFields(fields), OrganizationMemberships: memberships.rows, OrganizationMembershipsWithheld: withheld.server}
			visible := !withheld.hidden
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				head := dash(dto.Name)
				if head == "—" && dto.Handle != nil && *dto.Handle != "" {
					head = "@" + *dto.Handle
				}
				if head == "—" {
					head = dto.ID
				}
				roles := "—"
				if len(dto.Roles) > 0 {
					roles = strings.Join(dto.Roles, ", ")
				}
				fmt.Fprintf(w, "%s\n  id: %s\n  handle: %s\n  email: %s\n  github: %s\n  provider: %s\n  roles: %s\n",
					output.SafeCell(head), output.SafeCell(dto.ID), output.SafeCell(dash(dto.Handle)), output.SafeCell(dash(dto.Email)),
					output.SafeCell(dash(dto.GithubUsername)), output.SafeCell(dash(dto.IdentityProvider)), output.SafeCell(roles))
				switch {
				case len(dto.OrganizationMemberships) > 0:
					fmt.Fprintln(w, "  organizations:")
					for _, m := range dto.OrganizationMemberships {
						fmt.Fprintf(w, "    %s (%s)  %s\n", output.SafeCell(m.Organization.Name), output.SafeCell(m.Organization.URN), output.SafeCell(m.Role))
					}
				case visible:
					fmt.Fprintln(w, "  organizations: none")
				default:
					fmt.Fprintln(w, "  organizations: not shown to you")
				}
				return nil
			})
		},
	}
}
