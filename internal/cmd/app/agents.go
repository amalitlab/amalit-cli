package app

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/approster"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/bootcompile"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// newCmdAgent builds `amalit app agent <command>` — the App-agents surface
// (#408).
//
// The AppAgent join is a general App concept (cor:dmo:050:03) and multi-agent
// Apps predate the team feature (spec 023), but the only command that listed
// an App's agents was `amalit team roster`. Someone holding a plain
// WORKSTATION App has no reason to look under `team`, so the likely wrong turn
// was `amalit agent list --app <a>` — which looks right and silently returns
// every readable agent, because --app is the App-CONTEXT flag rather than a
// filter (#383). The discoverability gap routed people at the one command that
// gives a plausible wrong answer.
//
// The write half (`agent add` / `agent remove`, #389) wraps the server's
// installAgentIntoApp / uninstallAgentFromApp — see agent_membership.go.
func newCmdAgent(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "agent <command>",
		Aliases: []string{"agents"},
		Short:   "Agents installed in an App",
	}
	cmd.AddCommand(newCmdAgentList(f))
	cmd.AddCommand(newCmdAgentAdd(f))
	cmd.AddCommand(newCmdAgentRemove(f))
	cmd.AddCommand(newCmdAgentSetBootPrompt(f))
	cmd.AddCommand(newCmdAgentSetMain(f))
	cmd.AddCommand(newCmdAgentCustomize(f))
	cmd.AddCommand(bootcompile.NewAppAgent(f))
	return cmd
}

// installProvenanceFloor is the date hadron-server#3446 (AppAgent.installMethod and
// importer) was merged into the server.
const installProvenanceFloor = "2026-11-05"

func newCmdAgentList(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list [<app-ref>]",
		Aliases: []string{"ls"},
		Short:   "List the Agents installed in an App",
		Long: `List the Agents installed in an App: which Agents does this App run? Give the
App as the argument (ID or URN), or leave it out to use --app or the active App.

Note that "amalit agent list --app <a>" does NOT answer this: --app is the
App-context flag, not a filter, so that command returns every Agent you can read
whichever App you name. This command is the filter.

For a team App this is the roster of Agents the team's workers can be cast from.
The named staff (the workers cast from these Agents) is "amalit team worker
list". Columns: AGENT, ROLE (blank for an Agent with no persona role), AGENT
URN, ID, BOOT PROMPT (NEXT BIND), INSTALL, IMPORTER and MAIN (shown when the server reports a main Agent). INSTALL says how the
Agent got here: "installed" for an Agent installed directly, "derived" for one
that arrived because another installed Agent imports it, and IMPORTER names that
Agent. They are answered only when you may read every installed Agent;
otherwise every row shows "?" and --json has installMethod and importer null,
which does not tell you how an Agent was installed.

BOOT PROMPT (NEXT BIND) is what a new session would be given if it started now:
the source level, the compiled node and the served revision, or the reason it
cannot be served. It is not the prompt of a session already running. Only
BOOT_PROMPT_NOT_SET means none is set; a blank means not visible to you or
unknown. Approval is never inferred from a pointer.

Only Agents you may read are listed. When you may not see the roster, the table
says "roster withheld (not visible to you)", --json prints null (not []), and
the exit code is still 0. When only some Agents are hidden it prints "N
installed (M not visible to you)" above the readable ones, and --json holds just
those: it is not a count of installs. An App with no Agents prints "0 readable
agents" and --json prints [].

The App's main Agent is the one Agent the App names as its own (set it with app
agent set-main). It is named above the table ("main agent: <name> (<urn>)") and
its row has "main" in the MAIN column; only a row whose id is the main Agent's is
marked, never the first or oldest. The line says "main agent: none" only when you
may see every installed Agent; otherwise it says "none, or not visible to you",
because the server does not say which. A server that does not report a main Agent
prints no line and no MAIN column.

--json keeps its existing keys and adds isMainAgent on every row (true for the
main Agent's row, false for the other listed rows; the key is left out when the
server does not report a main Agent), pointerLevel, compiledNodeId, servedRevSeq,
bootPromptRefusal (null when none) and, when known, bootPromptUrn.
A server before ` + installProvenanceFloor + ` refuses the install method and importer fields (exit 2);
nothing is guessed in their place.`,
		Example: `  amalit app agent list hrn:app:acme.com:support
  amalit app agent list --app hrn:app:acme.com:eng-team --json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			appRef := ""
			if len(args) == 1 {
				var err error
				if appRef, err = cmdutil.CanonicalAppRef("<app-ref>", args[0]); err != nil {
					return err
				}
			} else {
				ambient, err := f.App()
				if err != nil {
					return err
				}
				appRef = ambient
			}
			if appRef == "" {
				return exitcode.Newf(exitcode.Usage,
					"no App — pass one as the argument, use --app <ref>, or set a default with `amalit app set-active`")
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			r, err := approster.FetchEffective(cmd.Context(), client, appRef)
			if err != nil {
				return err
			}
			return output.Write(f.IOStreams, f.JSON, r.Members, func(w io.Writer) error {
				return approster.Render(w, r)
			})
		},
	}
	return cmd
}

// appAgentBootPromptDTO is the stable --json shape of `app agent
// set-boot-prompt`: the install's pointer after the write. The Agent and App
// keys are null when the server withholds them (an installation alone does not
// grant a read of the definition); the pointer pair is null when unset or
// withheld.
type appAgentBootPromptDTO struct {
	AppID                   *string `json:"appId"`
	AppURN                  *string `json:"appUrn"`
	AgentID                 *string `json:"agentId"`
	AgentURN                *string `json:"agentUrn"`
	AgentName               *string `json:"agentName"`
	BootPromptRef           *string `json:"bootPromptRef"`
	BootPromptTargetDeleted *bool   `json:"bootPromptTargetDeleted"`
}

// newCmdAgentSetBootPrompt backs `amalit app agent set-boot-prompt` (cli#916
// C2, #2045 S8): an installed Agent's boot-prompt pointer for one App. As
// `agent set-boot-prompt`: one mutation, an explicit null clears, and no
// worker session is sent (R23).
func newCmdAgentSetBootPrompt(f *cmdutil.Factory) *cobra.Command {
	var clear bool
	var memory string
	cmd := &cobra.Command{
		Use:   "set-boot-prompt <app> <agent> (<node-ref> | --clear)",
		Short: "Point an installed Agent at a compiled boot prompt for this App, or clear it",
		Long: `Set the boot-prompt pointer of an Agent installed in this App, or remove it
with --clear. The node must be a compiled boot prompt in this App's install
memory for that Agent; the server checks that, and the CLI looks nothing up
first. Setting the pointer does not approve the prompt: approval is checked
when it is served.

<node-ref> is a node id or a fully-qualified node URN, or a bare loc with
-m/--memory. Only the App's manager may set it, acting as themselves: the
command never sends a bound worktree's worker session, and the server refuses
one (exit 8).

Exit codes: 2 for a node that is not a compiled prompt, has the wrong role or
is in the wrong memory; 4 when the node is missing or not readable (one answer
for both); 8 when you may not manage the App.`,
		Example: `  amalit app agent set-boot-prompt hrn:app:acme.com:eng-team hrn:agent:acme.com:iris hrn:node:acme.com:eng-team-iris:boot:compiled
  amalit app agent set-boot-prompt hrn:app:acme.com:eng-team hrn:agent:acme.com:iris --clear`,
		Args: cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			appRef, err := cmdutil.CanonicalAppRef("<app>", args[0])
			if err != nil {
				return err
			}
			agentRef := strings.TrimSpace(args[1])
			if agentRef == "" {
				return exitcode.Newf(exitcode.Usage, "the agent reference is empty")
			}
			nodeRef, err := cmdutil.BootPromptNodeRef(memory, args[2:], clear)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.SetAppAgentBootPrompt(cmd.Context(), client, appRef, agentRef, nodeRef)
			if err != nil {
				return api.MapError(err)
			}
			row := resp.SetAppAgentBootPrompt
			if row == nil {
				return exitcode.Newf(exitcode.Error, "server returned no AppAgent row")
			}
			dto := appAgentBootPromptDTO{BootPromptRef: row.BootPromptRef, BootPromptTargetDeleted: row.BootPromptTargetDeleted}
			if row.App != nil {
				dto.AppID, dto.AppURN = &row.App.Id, &row.App.Urn
			}
			if row.Agent != nil {
				dto.AgentID, dto.AgentURN, dto.AgentName = &row.Agent.Id, &row.Agent.Urn, &row.Agent.Name
			}
			verb := "✓ set boot prompt of"
			if clear {
				verb = "✓ cleared boot prompt of"
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "%s %s in %s\n  boot prompt: %s\n", verb, orRef(dto.AgentURN, agentRef), orRef(dto.AppURN, appRef), cmdutil.BootPromptLabel(dto.BootPromptRef, dto.BootPromptTargetDeleted))
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "remove the install's boot-prompt pointer instead of setting one")
	cmd.Flags().StringVarP(&memory, "memory", "m", "", "memory of a bare <node-ref> loc (hrn:mem:<root>:<slug>)")
	return cmd
}

// orRef prints the server's URN when it returned one, else the ref as sent.
func orRef(urn *string, sent string) string {
	if urn != nil && *urn != "" {
		return *urn
	}
	return sent
}

// mainAgentDTO is the stable --json shape of `app agent set-main`: the App after the write. The mainAgent keys are
// null when the server withholds the Agent (the caller may not read it); they are always present.
type mainAgentDTO struct {
	AppID         string  `json:"appId"`
	AppURN        string  `json:"appUrn"`
	AppName       string  `json:"appName"`
	MainAgentID   *string `json:"mainAgentId"`
	MainAgentURN  *string `json:"mainAgentUrn"`
	MainAgentName *string `json:"mainAgentName"`
}

// newCmdAgentSetMain backs `amalit app agent set-main` (cli#4535): setAppMainAgent. One mutation; the server judges
// the caller (as installAgentIntoApp), so the CLI checks nothing but that both refs are given.
func newCmdAgentSetMain(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "set-main <app> <agent>",
		Short: "Set which installed Agent is the App's main Agent",
		Long: `Set which Agent is the App's main Agent. An App has at most one. It is the Agent
the App's "agent" read answers with, and the one the App names itself by when
a single Agent has to stand for it. Both refs take an ID or a URN, and both are
required: <app> is not taken from --app or the active App.

The Agent must be installed in the App by its own installation: with app agent
add, or when the App was created. One installed only through another Agent's
import, or not at all, is refused (exit 2; app agent add explains the two). An
Agent you cannot read that is not installed answers as an absent one (exit 4).

The main Agent cannot be uninstalled (app agent remove refuses it, exit 5, also
when it is the App's only Agent): to replace it, name another installed Agent here,
then uninstall the former one. It is null after the main Agent is hard-deleted
(for example when its owner's account is erased), and for an App whose main Agent
was cleared before the server made the main Agent permanent; no successor is picked
then: this is the command that names one. It changes nothing else, and naming the
current main Agent again is accepted.

Who may: as app agent add, the owner of a user-owned App, or an organization
member with CONTRIBUTOR or higher on an organization-owned App's organization.
The server decides: others are refused (exit 8), an uninstalled App is
refused as a conflict (exit 5), and an App that cannot be found or read is
not found (exit 4).

Output: "✓ main Agent of <app urn> is now <agent urn> (<name>)". If the server
withholds the Agent from you, the line says the Agent was named and shows the
ref you gave. --json is a flat object, the App after the write: appId, appUrn,
appName, and mainAgentId, mainAgentUrn, mainAgentName, which are always present
and null when the Agent is withheld.`,
		Example: `  amalit app agent set-main hrn:app:acme.com:eng-team hrn:agent:acme.com:iris
  amalit app agent set-main acme.com:eng-team hrn:agent:acme.com:iris --json`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			appRef, err := cmdutil.CanonicalAppRef("<app>", args[0])
			if err != nil {
				return err
			}
			agentRef := strings.TrimSpace(args[1])
			if agentRef == "" {
				return exitcode.Newf(exitcode.Usage, "the agent reference is empty")
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.SetAppMainAgent(cmd.Context(), client, appRef, agentRef)
			if err != nil {
				return api.MapError(err)
			}
			row := resp.SetAppMainAgent
			if row == nil {
				return exitcode.Newf(exitcode.Error, "server returned no App")
			}
			dto := mainAgentDTO{AppID: row.Id, AppURN: row.Urn, AppName: row.Name}
			if row.MainAgent != nil {
				dto.MainAgentID, dto.MainAgentURN, dto.MainAgentName = &row.MainAgent.Id, &row.MainAgent.Urn, &row.MainAgent.Name
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if dto.MainAgentURN == nil {
					_, err := fmt.Fprintf(w, "✓ named %s the main Agent of %s (the server withholds it from you)\n", agentRef, dto.AppURN)
					return err
				}
				_, err := fmt.Fprintf(w, "✓ main Agent of %s is now %s (%s)\n", dto.AppURN, *dto.MainAgentURN, orRef(dto.MainAgentName, agentRef))
				return err
			})
		},
	}
	return cmd
}
