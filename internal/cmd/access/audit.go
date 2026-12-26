package access

import (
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

// maxAuditResources is effectiveAccesses' limit: more is BAD_USER_INPUT before any work, never a shorter list
// (hadron-server #8600, cor:api:040:02). The CLI refuses it first and does not split the list into batches, so a
// FORBIDDEN can never arrive after part of the answer has been printed.
const maxAuditResources = 200

// auditEntryDTO is one resource's effective access: checkDTO without the user, which the audit names once.
type auditEntryDTO struct {
	Resource  checkResourceDTO `json:"resource"`
	CanRead   bool             `json:"canRead"`
	CanWrite  bool             `json:"canWrite"`
	CanManage bool             `json:"canManage"`
	CanDelete bool             `json:"canDelete"`
	Role      *string          `json:"role"`
	Grants    []grantDTO       `json:"grants"`
}

// auditDTO is the stable --json shape for `access audit`. Resources holds the refs as given, trimmed (as sent).
// Resources and Accesses are positional: Accesses[i] answers Resources[i], and is null when that resource is absent
// or the caller cannot open it. The two are the same null on purpose (cor:acl:060:01, QAEB = A), so no field may
// tell them apart.
type auditDTO struct {
	User      checkUserDTO     `json:"user"`
	Resources []string         `json:"resources"`
	Accesses  []*auditEntryDTO `json:"accesses"`
}

// unavailableCell is what a null entry prints in the ROLE column, with "—" in the others. It names no cause: an
// absent resource and one the caller cannot open must read the same. "—" appears nowhere else in the table (an
// answered row with no role or no grants says "none"), so it only ever means "unknown".
const unavailableCell = "unavailable"

func newCmdAudit(f *cmdutil.Factory) *cobra.Command {
	var userRef string
	cmd := &cobra.Command{
		Use:   "audit <resource>... [--user <user>]",
		Short: "Show one user's effective access to several resources",
		Long: `Show the effective access one user has to each of up to 200
resources, in one request. The server works the answer out; nothing is changed.

Without --user the user is you, so anyone signed in can audit their own access.
--user takes a user id, email, handle or @handle, as access check does; an
empty --user is refused (exit 2) rather than read as you. Each
<resource> is a full URN, as for access check: hrn:mem:…, hrn:node:…, hrn:app:…,
hrn:agent:…, hrn:org:… or hrn:user:…, or a bare AI service config id. A
shorthand such as acme.com:kb is refused (exit 2) before anything is sent.

Who may audit someone else: a platform admin, ADMIN or OWNER in the org that
owns the resource, or the owner authority that applies, as for access check.
Each resource is judged on its own. A resource you cannot open is an
"unavailable" row, and the audit still exits 0, even when every row is
unavailable. Only a resource you can open but may not audit the user on refuses
the whole audit (exit 8, nothing printed). An unknown user exits 4. More than
200 resources is refused (exit 2); split the list yourself.

A reference that starts with a scheme (hrn:…) but is malformed is not checked
here: it is sent as given and the server decides. The server may answer it with
an unavailable row, like any resource it cannot show, or refuse the whole call
as a bad input (exit 2, nothing printed); neither tells you whether the
resource is malformed, absent or one you cannot open.

A resource that does not exist and one you cannot open give the same answer,
"unavailable" with "—" in the other columns, so the audit never tells you which
resources exist. A resource the user has no access to is an answer of its own:
role and grants "none", and ✗ for each capability.

Output: one row per resource, in the order given (a resource given twice is
answered twice): RESOURCE, ROLE, READ, WRITE, MANAGE, DELETE as ✓/✗, and
GRANTS, the grant sources. access check <user> <resource> shows one resource's
grants in full. --json gives user, resources (as given, trimmed) and accesses:
one entry per resource at the same place, with resource {urn, kind}, canRead,
canWrite, canManage, canDelete, role and grants [{source, role, via}], or null
for an unavailable resource. The table is for people: in it "unavailable" sits
in the ROLE column. Scripts should read --json, where that resource is null.`,
		Example: `  amalit access audit hrn:mem:acme.com:kb hrn:app:acme.com:support
  amalit access audit --user alice@acme.com hrn:mem:acme.com:kb hrn:node:acme.com:kb:start-here
  amalit access audit --user @alice hrn:mem:acme.com:kb --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// An explicitly empty --user (--user "$VAR" with VAR unset) is not the default: refuse it rather than
			// audit the caller in place of the user that was meant.
			if cmd.Flags().Changed("user") && strings.TrimSpace(userRef) == "" {
				return exitcode.Newf(exitcode.Usage, "--user is empty; name a user, or leave --user out to audit yourself")
			}
			if len(args) == 0 {
				return exitcode.Newf(exitcode.Usage, "name at least one resource to audit")
			}
			if len(args) > maxAuditResources {
				return exitcode.Newf(exitcode.Usage,
					"%d resources given; an audit takes at most %d, so split the list", len(args), maxAuditResources)
			}
			resources := make([]string, len(args))
			for i, a := range args {
				r, err := normalizeResourceRef(a)
				if err != nil {
					return err
				}
				resources[i] = r
			}

			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			user, err := auditSubject(cmd, client, userRef)
			if err != nil {
				return err
			}

			resp, err := gen.EffectiveAccesses(cmd.Context(), client, user.ID, resources)
			if err != nil {
				return api.MapError(err)
			}
			if resp == nil || len(resp.EffectiveAccesses) != len(resources) {
				got := 0
				if resp != nil {
					got = len(resp.EffectiveAccesses)
				}
				return exitcode.Newf(exitcode.Error,
					"the server answered %d entries for %d resources; nothing is printed", got, len(resources))
			}

			dto := auditDTO{User: user, Resources: resources, Accesses: make([]*auditEntryDTO, len(resources))}
			for i, ea := range resp.EffectiveAccesses {
				if ea == nil {
					continue
				}
				e := &auditEntryDTO{
					Resource:  checkResourceDTO{URN: canonicalResourceURN(ea.ResourceKind, ea.ResourceUrn), Kind: ea.ResourceKind},
					CanRead:   ea.CanRead,
					CanWrite:  ea.CanWrite,
					CanManage: ea.CanManage,
					CanDelete: ea.CanDelete,
					Role:      ea.Role,
					Grants:    []grantDTO{},
				}
				for _, g := range ea.Grants {
					if g != nil {
						e.Grants = append(e.Grants, grantDTO{Source: string(g.Source), Role: g.Role, Via: g.Via})
					}
				}
				dto.Accesses[i] = e
			}

			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				return renderAudit(w, dto)
			})
		},
	}
	cmd.Flags().StringVar(&userRef, "user", "", "the user to audit: an id, email, handle or @handle (default: you)")
	return cmd
}

// auditSubject is the user the audit is about: --user resolved as access check resolves <user>, else the caller.
func auditSubject(cmd *cobra.Command, client graphql.Client, ref string) (checkUserDTO, error) {
	if ref != "" {
		u, _, err := cmdutil.ResolveUser(cmd, client, ref)
		if err != nil {
			return checkUserDTO{}, err
		}
		return checkUserDTO{ID: u.Id, Name: u.Name, Email: u.Email, Handle: u.Handle}, nil
	}
	resp, err := gen.Me(cmd.Context(), client)
	if err != nil {
		return checkUserDTO{}, api.MapError(err)
	}
	if resp == nil || resp.Me == nil || resp.Me.Id == "" {
		return checkUserDTO{}, exitcode.Newf(exitcode.Usage,
			"this credential is not a signed-in user, so there is no \"you\" to audit; name the user with --user")
	}
	return checkUserDTO{ID: resp.Me.Id, Name: resp.Me.Name, Email: resp.Me.Email, Handle: resp.Me.Handle}, nil
}

func renderAudit(w io.Writer, dto auditDTO) error {
	fmt.Fprintf(w, "User: %s (%s)\n\n", output.SafeCell(userLabel(dto.User)), output.SafeCell(dto.User.ID))
	t := output.NewTable(w, "RESOURCE", "ROLE", "READ", "WRITE", "MANAGE", "DELETE", "GRANTS")
	for i, e := range dto.Accesses {
		res := output.SafeCell(dto.Resources[i])
		if e == nil {
			t.Row(res, unavailableCell, "—", "—", "—", "—", "—")
			continue
		}
		sources := make([]string, 0, len(e.Grants))
		for _, g := range e.Grants {
			sources = append(sources, g.Source)
		}
		grants := "none"
		if len(sources) > 0 {
			grants = strings.Join(sources, ", ")
		}
		role := "none"
		if e.Role != nil && *e.Role != "" {
			role = *e.Role
		}
		t.Row(res, output.SafeCell(role), checkMark(e.CanRead), checkMark(e.CanWrite),
			checkMark(e.CanManage), checkMark(e.CanDelete), output.SafeCell(grants))
	}
	return t.Flush()
}
