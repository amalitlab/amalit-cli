package memory

import (
	"fmt"
	"io"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// memberWriteRule is who may add, change or remove a member (cor:dmo:060:07;
// the ownerless-group exception is hadron-server#6765).
const memberWriteRule = `Only an owner of the memory may do this. While an organization's group memory
has no owner member, an OWNER of that organization may, acting as themselves.`

func newCmdMember(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "member <command>",
		Aliases: []string{"members"},
		Short:   "Give people access to a group memory",
		Long: `Add, change and remove the members of a group memory: give people access to
it as reader, writer or owner.

` + memberWriteRule + `

The last owner cannot be removed or demoted. A member finds the memory in
memory list.

` + accessHelp,
		Example: `  hadron memory member add hrn:mem:acme.com:team --user jane@acme.com --role writer
  hadron memory member list hrn:mem:acme.com:team
  hadron memory member rm hrn:mem:acme.com:team --user jane@acme.com --yes`,
	}
	cmd.AddCommand(newCmdMemberLs(f))
	cmd.AddCommand(newCmdMemberAdd(f))
	cmd.AddCommand(newCmdMemberSetRole(f))
	cmd.AddCommand(newCmdMemberRm(f))
	return cmd
}

func newCmdMemberLs(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "list <memoryRef>",
		Aliases: []string{"ls"},
		Short:   "List a memory's members",
		Long: `List the people with access to a group memory: their user id, name,
email and role. People with access through a share or an organization
subscription are not listed (memory share list, memory subscription list).`,
		Example: `  hadron memory member list hrn:mem:acme.com:team
  hadron memory member list hrn:mem:acme.com:team --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			members, err := listMembers(cmd, client, args[0])
			if err != nil {
				return err
			}
			return output.Write(f.IOStreams, f.JSON, members, func(w io.Writer) error {
				t := output.NewTable(w, "USER ID", "NAME", "EMAIL", "ROLE")
				for _, m := range members {
					t.Row(output.SafeCell(m.User.ID), output.SafeCell(accessDash(m.User.Name)), output.SafeCell(accessDash(m.User.Email)), output.SafeCell(m.Role))
				}
				return t.Flush()
			})
		},
	}
}

// memberPageSize is the server's largest memoryMembers page.
const memberPageSize = 200

// listMembers reads every member through memoryMembers, sending the URN as
// given (cli#3988): memory(ref:) is null for an organization OWNER or ADMIN who
// is not a member, whom memoryMembers admits (hadron-server#6784). A server
// that rejects exactly that field is read the old way.
func listMembers(cmd *cobra.Command, client graphql.Client, arg string) ([]memberDTO, error) {
	ref, err := memberRef(arg)
	if err != nil {
		return nil, err
	}
	rows, err := api.CollectHasMore(func(offset int) ([]*gen.MemoryMemberListMemoryMembersMemoryMembersPageItemsMemoryMember, int, bool, error) {
		r, err := gen.MemoryMemberList(cmd.Context(), client, ref, memberPageSize, offset)
		if err != nil {
			return nil, 0, false, err
		}
		if r.MemoryMembers == nil {
			return nil, 0, false, exitcode.Newf(exitcode.Error, "server returned no member page")
		}
		return r.MemoryMembers.Items, r.MemoryMembers.Total, r.MemoryMembers.HasMore, nil
	}, func(m *gen.MemoryMemberListMemoryMembersMemoryMembersPageItemsMemoryMember) *string {
		if m == nil || m.User == nil {
			return nil
		}
		return &m.User.Id
	})
	if api.IsFrameworkValidationOnlyFor(err, "memoryMembers") {
		return listMembersByMemory(cmd, client, arg)
	}
	if api.OnlyErrorCodes(err, "MEMORY_NOT_FOUND") {
		return nil, api.WithServerCode(notFoundMemory(), err)
	}
	if err != nil {
		return nil, api.MapErrorKeepingCode(err)
	}
	members := make([]memberDTO, 0, len(rows))
	for _, m := range rows {
		if m == nil || m.User == nil {
			continue
		}
		members = append(members, memberDTO{Role: string(m.Role), User: userFromMemFields(m.User.MemUserFields)})
	}
	return members, nil
}

// listMembersByMemory is the read through memory(ref:){ members }, for a server
// without memoryMembers.
func listMembersByMemory(cmd *cobra.Command, client graphql.Client, arg string) ([]memberDTO, error) {
	memID, err := resolveMemoryID(cmd, client, arg)
	if err != nil {
		return nil, err
	}
	resp, err := gen.MemoryMembers(cmd.Context(), client, memID)
	if api.OnlyErrorCodes(err, "MEMORY_NOT_FOUND") {
		return nil, api.WithServerCode(notFoundMemory(), err)
	}
	if err != nil {
		return nil, api.MapErrorKeepingCode(err)
	}
	if resp.Memory == nil {
		return nil, notFoundMemory()
	}
	members := make([]memberDTO, 0, len(resp.Memory.Members))
	for _, m := range resp.Memory.Members {
		if m == nil || m.User == nil {
			continue
		}
		members = append(members, memberDTO{Role: string(m.Role), User: userFromMemFields(m.User.MemUserFields)})
	}
	return members, nil
}

func newCmdMemberAdd(f *cmdutil.Factory) *cobra.Command {
	var user, role string
	cmd := &cobra.Command{
		Use:   "add <memoryRef> --user <user> --role <owner|writer|reader>",
		Short: "Add a member to a group memory, or change their role",
		Long: `Give a person access to a group memory with a role. If they are already a
member, their role changes to the one you give, so running it twice is safe.
The memory then shows in their memory list, and they can do what the role
allows (see memory member).

` + memberWriteRule + `

--user takes a user id, email, handle or hrn:user:<handle> URN.`,
		Example: `  hadron memory member add hrn:mem:acme.com:team --user jane@acme.com --role writer
  hadron memory member add hrn:mem:acme.com:team --user jane --role reader`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := parseMemberRole(role)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			memRef, err := memberRef(args[0])
			if err != nil {
				return err
			}
			resp, err := gen.AddMemoryMember(cmd.Context(), client, memRef, user, r)
			if err != nil {
				return api.MapError(err)
			}
			if resp.AddMemoryMember == nil || resp.AddMemoryMember.MemoryMember == nil {
				return exitcode.Newf(exitcode.Error, "server returned no member")
			}
			m := resp.AddMemoryMember.MemoryMember
			return emitMember(f, "✓ added", memberDTO{Role: string(m.Role), User: userFromMemFields(m.User.MemUserFields)})
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "user (ID, email, handle, or hrn:user:<handle> URN) (required)")
	cmd.Flags().StringVar(&role, "role", "", "role: owner, writer, or reader (required)")
	_ = cmd.MarkFlagRequired("user")
	_ = cmd.MarkFlagRequired("role")
	return cmd
}

func newCmdMemberSetRole(f *cmdutil.Factory) *cobra.Command {
	var user, role string
	cmd := &cobra.Command{
		Use:     "set-role <memoryRef> --user <user> --role <owner|writer|reader>",
		Short:   "Change a member's role",
		Long:    "Change the role of a group memory's member.\n\n" + memberWriteRule,
		Example: `  hadron memory member set-role hrn:mem:acme.com:team --user jane --role reader`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := parseMemberRole(role)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			memRef, err := memberRef(args[0])
			if err != nil {
				return err
			}
			resp, err := gen.UpdateMemoryMemberRole(cmd.Context(), client, memRef, user, r)
			if err != nil {
				return api.MapError(err)
			}
			if resp.UpdateMemoryMemberRole == nil || resp.UpdateMemoryMemberRole.MemoryMember == nil {
				return exitcode.Newf(exitcode.Error, "server returned no member")
			}
			m := resp.UpdateMemoryMemberRole.MemoryMember
			return emitMember(f, "✓ set", memberDTO{Role: string(m.Role), User: userFromMemFields(m.User.MemUserFields)})
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "user (ID, email, handle, or hrn:user:<handle> URN) (required)")
	cmd.Flags().StringVar(&role, "role", "", "new role: owner, writer, or reader (required)")
	_ = cmd.MarkFlagRequired("user")
	_ = cmd.MarkFlagRequired("role")
	return cmd
}

func newCmdMemberRm(f *cmdutil.Factory) *cobra.Command {
	var user string
	var yes bool
	cmd := &cobra.Command{
		Use:     "rm <memoryRef> --user <user>",
		Aliases: []string{"remove"},
		Short:   "Remove a member from a memory",
		Long:    "Remove a member from a group memory.\n\n" + memberWriteRule,
		Example: `  hadron memory member rm hrn:mem:acme.com:team --user jane --yes`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			memRef, err := memberRef(args[0])
			if err != nil {
				return err
			}
			if err := cmdutil.ConfirmDeletion(f.IOStreams, yes, "member "+user+" from memory "+args[0]); err != nil {
				return err
			}
			if _, err := gen.RemoveMemoryMember(cmd.Context(), client, memRef, user); err != nil {
				return api.MapError(err)
			}
			dto := map[string]string{"memory": args[0], "user": user, "status": "removed"}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ removed %s from memory %s\n", user, args[0])
				return err
			})
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "user to remove (ID, email, handle, or hrn:user:<handle> URN) (required)")
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	_ = cmd.MarkFlagRequired("user")
	return cmd
}

// memberRef is the memory ref a member command sends: the URN as given
// (validated and canonicalized locally), not first resolved through
// memory(ref:). That read is null for some callers the server admits on an
// owner-less group memory: an organization OWNER for the member writes
// (hadron-server#801, #6765), an OWNER or ADMIN for the member list
// (hadron-server#6784). A pre-lookup would stop them in the client (cli#3988);
// the server answers an unknown memory itself.
func memberRef(ref string) (string, error) {
	if err := validateMemoryRef(ref); err != nil {
		return "", err
	}
	return cmdutil.CanonicalMemoryRef(ref), nil
}
