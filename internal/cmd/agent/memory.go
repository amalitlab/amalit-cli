package agent

import (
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

// newCmdAgentMemory is `agent memory add|set-role|rm` (cli#58 slice 1). Each
// verb is exactly one mutation; refs are passed unchanged, and authority,
// role validation and locking stay server-owned.
func newCmdAgentMemory(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "Attach, re-role or detach a Memory on an Agent",
		Long: `Manage which Memories an Agent has. Each verb makes one server call and
passes the agent and memory references exactly as typed (ID, URN or handle);
the server resolves them and decides who may change an Agent's Memories.

A Memory's role on an Agent is ` + "`read`" + ` (the Agent may read the Memory) or
` + "`read-write`" + ` (it may also change it). The CLI sends the role as typed; the
server refuses a value outside the set.`,
	}
	cmd.AddCommand(newCmdAgentMemoryAdd(f), newCmdAgentMemorySetRole(f), newCmdAgentMemoryRm(f))
	return cmd
}

const retrievalFlagUsage = "set (--retrieval) or clear (--retrieval=false) the retrieval mark: the Agent's chat turns also search this Memory (omitted: nothing is sent)"

// retrievalFlag is the tri-state of --retrieval (cli#1905): nil when the user did not give
// the flag, so the wire omits it (false on a new item, unchanged on an existing one) and a
// default false never clears a mark.
func retrievalFlag(cmd *cobra.Command, v bool) *bool {
	if !cmd.Flags().Changed("retrieval") {
		return nil
	}
	return &v
}

// memoryArgs refuses blank refs before any call is made. TrimSpace only
// DETECTS blank input: the refs are returned exactly as typed, because the gate
// is raw pass-through and the server owns what a reference means.
func memoryArgs(args []string) (agentRef, memoryRef string, err error) {
	if strings.TrimSpace(args[0]) == "" {
		return "", "", exitcode.Newf(exitcode.Usage, "the agent reference is empty")
	}
	if strings.TrimSpace(args[1]) == "" {
		return "", "", exitcode.Newf(exitcode.Usage, "the memory reference is empty")
	}
	return args[0], args[1], nil
}

// emitAgentMemory renders the Agent a verb returned. A null result (the
// mutation is declared non-null, but a gateway or server fault can still send
// one) is an error, never a dereference.
func emitAgentMemory(f *cmdutil.Factory, a *gen.AgentFields, verb, memoryRef string) error {
	if a == nil {
		return exitcode.Newf(exitcode.Error, "server returned no agent")
	}
	dto := agentDTOFromFields(*a)
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "%s %s on agent %s (%s)\n", verb,
			output.SafeCell(memoryRef), output.SafeCell(dto.Name), output.SafeCell(dto.URN))
		return err
	})
}

func newCmdAgentMemoryAdd(f *cmdutil.Factory) *cobra.Command {
	var role string
	var retrieval bool
	cmd := &cobra.Command{
		Use:   "add <agent> <memory> [--role <role>]",
		Short: "Attach a Memory to an Agent",
		Long: `Attach a Memory to an Agent, at a role: "read" (the Agent may read it) or
"read-write" (it may also write). You need management access to the Agent and
read access to the Memory. If the Memory belongs to another organization, the
Agent's organization needs a live subscription that allows the link: a
READER-level one admits "read", a CONTRIBUTOR-level one "read-write".

Without --role the server picks the default role. --retrieval marks the Memory
for the Agent's chat retrieval (--retrieval=false leaves it unmarked); without the
flag nothing is sent and a new item is unmarked. The mark limits and never grants:
a chat turn reads the Memory only as far as its caller may. Prints "✓ attached <memory> on
agent <name> (<urn>)"; --json is the Agent as the server returned it. Attaching
does not copy or move the Memory. To change the role later use "amalit agent
memory set-role"; to detach it, "amalit agent memory rm".`,
		Example: `  amalit agent memory add hrn:agent:acme.com:bot hrn:mem:acme.com:notes --role read
  amalit agent memory add hrn:agent:acme.com:bot hrn:mem:acme.com:notes --role read-write
  amalit agent memory add hrn:agent:acme.com:bot hrn:mem:acme.com:notes --retrieval`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentRef, memoryRef, err := memoryArgs(args)
			if err != nil {
				return err
			}
			var rolePtr *string
			if cmd.Flags().Changed("role") {
				rolePtr = &role
			}
			retrievalPtr := retrievalFlag(cmd, retrieval)
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.AddMemoryToAgent(cmd.Context(), client, agentRef, memoryRef, rolePtr, retrievalPtr)
			if err != nil {
				return api.MapError(err)
			}
			var a *gen.AgentFields
			if r := resp.AddMemoryToAgent; r != nil {
				a = &r.AgentFields
			}
			return emitAgentMemory(f, a, "✓ attached", memoryRef)
		},
	}
	cmd.Flags().StringVar(&role, "role", "", "the Memory's role on the Agent: read or read-write (omitted: the server default; the server validates)")
	cmd.Flags().BoolVar(&retrieval, "retrieval", false, retrievalFlagUsage)
	return cmd
}

func newCmdAgentMemorySetRole(f *cmdutil.Factory) *cobra.Command {
	var role string
	var retrieval bool
	cmd := &cobra.Command{
		Use:   "set-role <agent> <memory> [--role <role>] [--retrieval[=false]]",
		Short: "Change an attached Memory's role or retrieval mark on an Agent",
		Long: `Change the role of a Memory that is already attached to an Agent: "read" (the
Agent may read it) or "read-write" (it may also write). The same gates apply as
on "amalit agent memory add": management access to the Agent and, for a Memory
from another organization, a live subscription whose level admits the role
(READER admits "read", CONTRIBUTOR "read-write"). Prints "✓ set role of <memory>
on agent <name> (<urn>)"; --json is the Agent as the server returned it.

Name at least one of --role and --retrieval. --retrieval[=false] sets or clears
the Memory's retrieval mark (the Agent's chat turns search it as well as the
chat's home Memory; it limits and never grants). Without --role the item's role
is kept, so toggling the mark needs no role.`,
		Example: `  amalit agent memory set-role hrn:agent:acme.com:bot hrn:mem:acme.com:notes --role read-write
  amalit agent memory set-role hrn:agent:acme.com:bot hrn:mem:acme.com:notes --retrieval
  amalit agent memory set-role hrn:agent:acme.com:bot hrn:mem:acme.com:notes --retrieval=false`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentRef, memoryRef, err := memoryArgs(args)
			if err != nil {
				return err
			}
			var rolePtr *string
			if cmd.Flags().Changed("role") {
				rolePtr = &role
			}
			retrievalPtr := retrievalFlag(cmd, retrieval)
			if rolePtr == nil && retrievalPtr == nil {
				return exitcode.Newf(exitcode.Usage, "name at least one of --role and --retrieval")
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.UpdateAgentMemoryRole(cmd.Context(), client, agentRef, memoryRef, rolePtr, retrievalPtr)
			if err != nil {
				return api.MapError(err)
			}
			var a *gen.AgentFields
			if r := resp.UpdateAgentMemoryRole; r != nil {
				a = &r.AgentFields
			}
			return emitAgentMemory(f, a, "✓ set role of", memoryRef)
		},
	}
	cmd.Flags().StringVar(&role, "role", "", "the new role: read or read-write (omitted: the role is kept; the server validates)")
	cmd.Flags().BoolVar(&retrieval, "retrieval", false, retrievalFlagUsage)
	return cmd
}

func newCmdAgentMemoryRm(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "rm <agent> <memory>",
		Aliases: []string{"remove"},
		Short:   "Detach a Memory from an Agent",
		Example: `  amalit agent memory rm hrn:agent:acme.com:bot hrn:mem:acme.com:notes --yes`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentRef, memoryRef, err := memoryArgs(args)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			if err := cmdutil.ConfirmDeletion(f.IOStreams, yes, "memory "+memoryRef+" from agent "+agentRef); err != nil {
				return err
			}
			resp, err := gen.RemoveMemoryFromAgent(cmd.Context(), client, agentRef, memoryRef)
			if err != nil {
				return api.MapError(err)
			}
			var a *gen.AgentFields
			if r := resp.RemoveMemoryFromAgent; r != nil {
				a = &r.AgentFields
			}
			return emitAgentMemory(f, a, "✓ detached", memoryRef)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	return cmd
}
