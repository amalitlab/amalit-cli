package memory

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

func newCmdShare(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "share <command>",
		Aliases: []string{"shares"},
		Short:   "Give one person access to your personal memory",
		Long: `Give one person access to a personal memory you own, as reader or writer. Only
you, the owner, may share it, change a share or remove one; the person can
leave a share themselves (share rm without --grantee). They find the memory
with memory list --shared-with-me. A share can have an end time (--ends-at on
create and set-role), after which the person has no access.

` + accessHelp,
		Example: `  amalit memory share create hrn:mem:jane:notes --grantee @sam --role reader
  amalit memory share list hrn:mem:jane:notes
  amalit memory share rm hrn:mem:jane:notes --grantee @sam --yes`,
	}
	cmd.AddCommand(newCmdShareLs(f))
	cmd.AddCommand(newCmdShareCreate(f))
	cmd.AddCommand(newCmdShareSetRole(f))
	cmd.AddCommand(newCmdShareRm(f))
	return cmd
}

func newCmdShareLs(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "list <memoryRef>",
		Aliases: []string{"ls"},
		Short:   "List who a memory is shared with",
		Long: `List the people a personal memory is shared with: their user id, name,
email, role and end time (— when the share never ends). A share whose end time
has passed stays listed, marked (ended): that person has no access until you
renew or clear the end time, or you can remove the share. In --json each share
has endsAt (null when it never ends) and ended. These are shares of this memory, given by its owner. To see
the memories other people have shared with you, use memory list
--shared-with-me. Only the memory's owner can list its shares; anyone else gets
exit 8, not an empty list. It needs a server released on or after
2026-12-16.`,
		Example: `  amalit memory share list hrn:mem:jane:notes
  amalit memory share list hrn:mem:jane:notes --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			memID, err := resolveMemoryID(cmd, client, args[0])
			if err != nil {
				return err
			}
			resp, err := gen.MemoryShares(cmd.Context(), client, memID)
			if err != nil {
				return api.MapError(err)
			}
			if resp.Memory == nil {
				return exitcode.Newf(exitcode.NotFound, "memory not found (the memory ref given is not shown)")
			}
			// shares is [] for everyone but the owner, so an empty list is only
			// real when the server says the caller may see it (cli#3565).
			if !resp.Memory.CanSeeShares {
				return exitcode.Newf(exitcode.Forbidden, "memory share list: only this memory's owner can see who it is shared with (exit 8)")
			}
			shares := make([]shareDTO, 0, len(resp.Memory.Shares))
			for _, s := range resp.Memory.Shares {
				if s == nil || s.Grantee == nil {
					continue
				}
				shares = append(shares, shareDTO{Role: string(s.Role), Grantee: userFromMemFields(s.Grantee.MemUserFields), EndsAt: s.EndsAt, Ended: s.Ended})
			}
			return output.Write(f.IOStreams, f.JSON, shares, func(w io.Writer) error {
				t := output.NewTable(w, "GRANTEE ID", "NAME", "EMAIL", "ROLE", "ENDS")
				for _, s := range shares {
					t.Row(output.SafeCell(s.Grantee.ID), output.SafeCell(accessDash(s.Grantee.Name)), output.SafeCell(accessDash(s.Grantee.Email)), output.SafeCell(s.Role), output.SafeCell(shareEndCell(s)))
				}
				return t.Flush()
			})
		},
	}
}

// shareEndCell is the ENDS column of share list.
func shareEndCell(s shareDTO) string {
	if s.Ended {
		return accessDash(s.EndsAt) + " (ended)"
	}
	return accessDash(s.EndsAt)
}

// shareEndFlags are --ends-at and --clear-ends-at on share create and set-role.
type shareEndFlags struct {
	at    string
	clear bool
}

func (e *shareEndFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&e.at, "ends-at", "", "when the share ends, an RFC 3339 time such as 2027-01-31T17:00:00Z; omit to keep it")
	cmd.Flags().BoolVar(&e.clear, "clear-ends-at", false, "remove the end time, so the share never ends")
}

// wire is the endsAt variable: nil omits it, so the server keeps the end time;
// JSON null clears it. Whether a time is in the past is the server's call, on
// its own clock.
func (e *shareEndFlags) wire(cmd *cobra.Command) (json.RawMessage, error) {
	set := cmd.Flags().Changed("ends-at")
	switch {
	case set && e.clear:
		return nil, exitcode.Newf(exitcode.Usage, "--ends-at and --clear-ends-at contradict each other: set an end time or remove it")
	case e.clear:
		return json.RawMessage("null"), nil
	case !set:
		return nil, nil
	}
	if _, ok := cmdutil.ParseStrictDateTime(e.at); !ok {
		return nil, exitcode.Newf(exitcode.Usage, "--ends-at takes an RFC 3339 time with a zone, such as 2027-01-31T17:00:00Z (--clear-ends-at removes the end time)")
	}
	return json.Marshal(e.at)
}

// endTimeHelp is shared by share create and set-role.
const endTimeHelp = `A share can have an end time. --ends-at sets it, --clear-ends-at removes it,
and with neither the request leaves the end time as it is (a new share never
ends). From the end time on the person has no access. You still see the share
in share list, marked (ended); to renew it, run this command again with a later
--ends-at or with --clear-ends-at. The server refuses a time that is not in the
future and changes nothing. This command needs a server released on or after
2026-12-16, with or without these flags.`

func newCmdShareCreate(f *cmdutil.Factory) *cobra.Command {
	var grantee, role string
	var end shareEndFlags
	cmd := &cobra.Command{
		Use:   "create <memoryRef> --grantee <user> --role <writer|reader>",
		Short: "Share a personal memory with one person, or change their role",
		Long: `Give one person access to a personal memory you own, as reader or writer.
If it is already shared with them, their role changes to the one you give. They
then find it with memory list --shared-with-me.

--grantee takes a user id, email, handle or hrn:user:<handle> URN. It names a
person just like --user on memory member; the flag is named for the person the
share is granted to.

` + endTimeHelp,
		Example: `  amalit memory share create hrn:mem:jane:notes --grantee usr_789 --role reader
  amalit memory share create hrn:mem:jane:notes --grantee jane@acme.com --role writer
  amalit memory share create hrn:mem:jane:notes --grantee @jane --role reader
  amalit memory share create hrn:mem:jane:notes --grantee @jane --role reader --ends-at 2027-01-31T17:00:00Z`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := parseShareRole(role)
			if err != nil {
				return err
			}
			endsAt, err := end.wire(cmd)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			memID, err := resolveMemoryID(cmd, client, args[0])
			if err != nil {
				return err
			}
			granteeID, err := cmdutil.ResolveUserID(cmd, client, grantee)
			if err != nil {
				return err
			}
			resp, err := gen.CreateMemoryShare(cmd.Context(), client, memID, granteeID, r, endsAt)
			if err != nil {
				return api.MapError(err)
			}
			if resp.CreateMemoryShare == nil || resp.CreateMemoryShare.MemoryShare == nil {
				return exitcode.Newf(exitcode.Error, "server returned no share")
			}
			s := resp.CreateMemoryShare.MemoryShare
			return emitShare(f, "✓ shared with", shareDTO{Role: string(s.Role), Grantee: userFromMemFields(s.Grantee.MemUserFields), EndsAt: s.EndsAt, Ended: s.Ended})
		},
	}
	cmd.Flags().StringVar(&grantee, "grantee", "", "user to share with (ID, email, handle, or hrn:user:<handle>) (required)")
	cmd.Flags().StringVar(&role, "role", "", "role: writer or reader (required)")
	end.register(cmd)
	_ = cmd.MarkFlagRequired("grantee")
	_ = cmd.MarkFlagRequired("role")
	return cmd
}

func newCmdShareSetRole(f *cmdutil.Factory) *cobra.Command {
	var grantee, role string
	var end shareEndFlags
	cmd := &cobra.Command{
		Use:   "set-role <memoryRef> --grantee <user> [--role <writer|reader>] [--ends-at <time>|--clear-ends-at]",
		Short: "Change a share's role or end time",
		Long: `Change the role of an existing share, its end time, or both. Give at least one
of --role, --ends-at and --clear-ends-at. Without --role the share keeps the
role it has now: the request carries no role, so a role changed in the meantime
is not overwritten.

` + endTimeHelp + `
Without --role this needs a server that treats the role as optional; an older
server refuses the call, and then --role (the role the share has) is the way to
change the end time.`,
		Example: `  amalit memory share set-role hrn:mem:jane:notes --grantee usr_789 --role writer
  amalit memory share set-role hrn:mem:jane:notes --grantee usr_789 --ends-at 2027-01-31T17:00:00Z
  amalit memory share set-role hrn:mem:jane:notes --grantee usr_789 --clear-ends-at
  amalit memory share set-role hrn:mem:jane:notes --grantee usr_789 --role reader --ends-at 2027-01-31T17:00:00Z`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var r *gen.MemoryShareRole
			if cmd.Flags().Changed("role") {
				parsed, err := parseShareRole(role)
				if err != nil {
					return err
				}
				r = &parsed
			}
			endsAt, err := end.wire(cmd)
			if err != nil {
				return err
			}
			if r == nil && endsAt == nil {
				return exitcode.Newf(exitcode.Usage, "nothing to change: give --role, --ends-at or --clear-ends-at")
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			memID, err := resolveMemoryID(cmd, client, args[0])
			if err != nil {
				return err
			}
			granteeID, err := cmdutil.ResolveUserID(cmd, client, grantee)
			if err != nil {
				return err
			}
			resp, err := gen.UpdateMemoryShareRole(cmd.Context(), client, memID, granteeID, r, endsAt)
			if err != nil {
				if r == nil && roleArgumentRequired(err) {
					// A server older than hadron-server#7258 requires the role. Nothing
					// was written; the CLI does not fill one in from an earlier read.
					return exitcode.Newf(exitcode.Usage, "this is an older server that still requires --role on share set-role; pass --role with the role the share has now to change only its end time")
				}
				return api.MapError(err)
			}
			if resp.UpdateMemoryShareRole == nil || resp.UpdateMemoryShareRole.MemoryShare == nil {
				return exitcode.Newf(exitcode.Error, "server returned no share")
			}
			s := resp.UpdateMemoryShareRole.MemoryShare
			return emitShare(f, "✓ set", shareDTO{Role: string(s.Role), Grantee: userFromMemFields(s.Grantee.MemUserFields), EndsAt: s.EndsAt, Ended: s.Ended})
		},
	}
	cmd.Flags().StringVar(&grantee, "grantee", "", "grantee user (ID, email, handle, or hrn:user:<handle>) (required)")
	cmd.Flags().StringVar(&role, "role", "", "new role: writer or reader; omit to keep the share's role")
	end.register(cmd)
	_ = cmd.MarkFlagRequired("grantee")
	return cmd
}

// roleArgumentRequired reports whether err is exactly the validator refusing a
// call that left out the role argument of updateMemoryShareRole: every error
// is a GRAPHQL_VALIDATION_FAILED naming the "role" argument as required, so a
// mixed or unrelated envelope keeps its own mapping. Only a server older than
// the one that made role optional answers this way, and it wrote nothing.
func roleArgumentRequired(err error) bool {
	return api.IsGraphQLValidationOnlyFor(err, "role") &&
		strings.Contains(err.Error(), "is required, but it was not provided")
}

func newCmdShareRm(f *cmdutil.Factory) *cobra.Command {
	var grantee string
	var yes bool
	cmd := &cobra.Command{
		Use:     "rm <memoryRef> [--grantee <user>]",
		Aliases: []string{"revoke", "delete"},
		Short:   "Remove a share on a memory (yours, or a grantee's if you own it)",
		Long: `Remove a MemoryShare.

With --grantee, the memory's owner removes that user's share. Without it, you
remove YOUR OWN share of a memory someone shared with you (leave) — that path
needs no ownership, only that the share is yours.`,
		Example: `  amalit memory share rm hrn:mem:jane:notes --grantee usr_789 --yes
  amalit memory share rm hrn:mem:sam:notes --yes   # leave a memory shared with you`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			// deleteMemoryShare takes a memoryRef (id OR URN), so hand it the
			// canonical ref rather than pre-resolving through memory(ref:):
			// that lookup can't see a SOFT-DELETED memory, and leaving one is
			// a case the server explicitly supports (hadron-server#785) —
			// resolving first would fail the command before the mutation ran.
			memRef := cmdutil.CanonicalMemoryRef(args[0])
			// Resolve (and validate) the grantee ref before prompting, so a
			// typo fails fast rather than after the confirmation. No --grantee
			// means "mine": leave granteeID nil and the server keys the delete
			// on the caller.
			var granteeID *string
			target := "your share"
			if grantee != "" {
				id, err := cmdutil.ResolveUserID(cmd, client, grantee)
				if err != nil {
					return err
				}
				granteeID = &id
				target = "share for " + grantee
			}
			if err := cmdutil.ConfirmDeletion(f.IOStreams, yes, target+" on memory "+args[0]); err != nil {
				return err
			}
			if _, err := gen.DeleteMemoryShare(cmd.Context(), client, memRef, granteeID); err != nil {
				return api.MapError(err)
			}
			// "removed" matches the sibling rm commands (member rm, subscription
			// rm), but the retained `revoke` alias keeps emitting its published
			// "revoked" so scripts that branch on the JSON status don't break on
			// what is only a rename.
			status := "removed"
			verb := "removed"
			if cmd.CalledAs() == "revoke" {
				status, verb = "revoked", "revoked"
			}
			dto := map[string]string{"memory": args[0], "grantee": grantee, "status": status}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ %s %s on memory %s\n", verb, target, args[0])
				return err
			})
		},
	}
	cmd.Flags().StringVar(&grantee, "grantee", "", "grantee user (ID, email, handle, or hrn:user:<handle>); omit to remove your own share")
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	return cmd
}
