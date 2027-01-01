package edge

import (
	"encoding/json"
	"io"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// createEdgeField is the mutation field its warnings are filed under.
const createEdgeField = "createEdge"

func newCmdAdd(f *cmdutil.Factory) *cobra.Command {
	var (
		memory      string
		from        string
		to          string
		name        string
		loc         string
		description string
		runnable    bool
		priority    int
		condition   string
		data        string
		edgeType    string
	)
	cmd := &cobra.Command{
		Use:     "create",
		Aliases: []string{"add"},
		Short:   "Create an edge between two nodes",
		Long: `Link one node to another: an edge from --from to --to, named --name
(the relationship, for example routes-to). Give both nodes as full node URNs
(hrn:node:<root>:<slug>:<loc>), or pass -m/--memory and give them as bare locs
in that memory. To link nodes in two different memories, use full URNs and
omit -m. You need write access to the --from node's memory.

On success it prints the link and the new edge's id, which edge update and
edge rm take:

  ✓ created  findings:flaky-ci → start-here  (routes-to)  <edge-id>

With --json the edge also carries sourceEdgeSetSeq: the starting node's edge-set
marker after this save. A node read (amalit node get --json) whose edgeSetSeq is
at least as large reflects this edge. 0 is a real marker; null means the edge is
held in another memory than its starting node or the server is older than the
marker, and a client given null re-reads the node's edges.

If the link is created and the server has advice about it, each warning is shown
on stderr, with or without --json, as
  warning: [<code>] <text> (existing link: <urn>)
where the part in brackets at the end appears when the server names a link. The
usual code is edge.create.reverse-exists: an edge with the same name already
points the other way. With --json the warnings are also in a "warnings" array of
{code, text, edgeUrn} (always present, [] when there is none). The exit code does
not change; a link that is refused shows no warning.

The edge's loc (its address inside the memory) is <from-loc>:<name>:<to-loc>
unless you set --loc, and it must be unique in the memory: creating the same
link twice fails and creates nothing. A node that does not exist, or that
you cannot read, is refused before anything is written.

Settings for automation (optional; an ordinary link needs none of them):
  --runnable    marks the edge as one that flows and task runs may follow
  --priority    orders the edges that leave one node; lower goes first (default 0)
  --condition   a JSONLogic expression; the edge applies only when it is true
                (no condition: always). It may read memory.*, chat.*, agent.*,
                message.data.*, now() and today().
  --data        any JSON value stored on the edge for your own use

--type labels the edge for machines that read it: a free-form string, relation
when you give none (an ordinary link needs none), at most 64 characters. It is
not the name: the name is what a reader sees, the type is what a program
filters on. Nothing routes on the type yet: a flow still follows the edge NAME
(next, next.2, ...), so --type next does not make an edge route. On a server
older than the type field --type is refused; leave it off there.`,
		Example: `  amalit edge create -m hrn:mem:acme.com:kb --from findings:flaky-ci --to start-here --name routes-to
  amalit edge create --from hrn:node:acme.com:kb:findings:flaky-ci --to hrn:node:acme.com:ops:runbook --name documents
  amalit edge create -m hrn:mem:acme.com:kb --from findings:flaky-ci --to start-here --name routes-to --type depends-on
  amalit edge create -m hrn:mem:acme.com:kb --from intake --to triage --name next --runnable --priority 1 --condition '{"==":[{"var":"message.data.kind"},"bug"]}'`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Validate local input before any network round-trip.
			var conditionArg, dataArg *json.RawMessage
			typeArg, err := typeFlagArg(cmd, edgeType)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("condition") {
				if conditionArg, err = parseJSONFlag("condition", condition); err != nil {
					return err
				}
			}
			if cmd.Flags().Changed("data") {
				if dataArg, err = parseJSONFlag("data", data); err != nil {
					return err
				}
			}

			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			// The skip below is safe only because neither ref composes with -m, which is
			// what ComposesWithMemory says; TestComposesWithMemoryAgreesWithResolveNodeRef3000
			// ties it to ResolveNodeRef, so a new branch there cannot silently diverge.
			// A memory ID on -m is read once for both endpoints (cli#3000), and only when an
			// endpoint is a bare loc: two URN endpoints name their own nodes, so -m (and a
			// fault reading it) must not affect them. After this the memory is a URN and the
			// two ResolveNodeRef calls below read nothing.
			// Bare --from/--to locs take the saved active memory when -m is absent (cli#1236); two
			// qualified endpoints name their own nodes, so the default is neither used nor announced.
			memory = cmdutil.MemoryOrActive(f, cmd, memory, from, to)
			if cmdutil.ComposesWithMemory(from) || cmdutil.ComposesWithMemory(to) {
				if memory, err = cmdutil.ResolveMemoryRefForNodes(cmd, client, memory); err != nil {
					return err
				}
			}
			sourceID, err := cmdutil.ResolveNodeRef(cmd, client, memory, from)
			if err != nil {
				return err
			}
			targetID, err := cmdutil.ResolveNodeRef(cmd, client, memory, to)
			if err != nil {
				return err
			}
			var priorityArg *int
			if cmd.Flags().Changed("priority") {
				priorityArg = &priority
			}
			var locArg, descArg *string
			if cmd.Flags().Changed("loc") {
				locArg = &loc
			}
			if cmd.Flags().Changed("description") {
				descArg = &description
			}
			var runnableArg *bool
			if cmd.Flags().Changed("runnable") {
				runnableArg = &runnable
			}

			// Only a warning filed under createEdgeField is shown; a later or foreign one is not.
			ctx, sink := api.WithWarningSinkForFields(cmd.Context(), createEdgeField)
			e, err := api.CreateEdgeWithMarker(ctx, client, sourceID, targetID, name, locArg, descArg, runnableArg, priorityArg, conditionArg, dataArg, typeArg)
			if err != nil {
				return api.MapError(err)
			}
			if e == nil {
				return exitcode.Newf(exitcode.Error, "createEdge returned no edge")
			}
			dto := edgeAddDTO{edgeDTO: edgeDTOFrom(e), Warnings: ownWarnings(sink, createEdgeField)}
			err = output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				t := output.NewTable(w)
				t.Row("✓ created", output.SafeCell(dto.SourceLoc+" → "+dto.TargetLoc), output.SafeCell("("+cmdutil.EdgeDisplay(e.Name, e.Loc)+")"), output.SafeCell(dto.ID))
				return t.Flush()
			})
			// After the receipt, in both modes, and even when writing it failed: the edge is already created.
			cmdutil.WriteWarnings(f, dto.Warnings)
			return err
		},
	}
	cmd.Flags().StringVarP(&memory, "memory", "m", "", "a memory ID or URN (hrn:mem:<root>:<slug>) to resolve bare --from/--to locs against; defaults to the active memory (memory set-active)")
	cmd.Flags().StringVar(&from, "from", "", "the node the link starts from: a node URN, or a bare loc with -m (required)")
	cmd.Flags().StringVar(&to, "to", "", "the node the link points to: a node URN, or a bare loc with -m (required)")
	cmd.Flags().StringVar(&name, "name", "", "relationship name, for example routes-to (required)")
	cmd.Flags().StringVar(&loc, "loc", "", "the edge's loc in the memory (default <from-loc>:<name>:<to-loc>)")
	cmd.Flags().StringVar(&description, "description", "", "a description of the link")
	cmd.Flags().BoolVar(&runnable, "runnable", false, "automation: flows and task runs may follow this edge")
	cmd.Flags().IntVar(&priority, "priority", 0, "automation: order among the edges leaving one node; lower goes first")
	cmd.Flags().StringVar(&condition, "condition", "", "automation: JSONLogic expression; the edge applies only when it is true")
	cmd.Flags().StringVar(&data, "data", "", "any JSON value to store on the edge")
	cmd.Flags().StringVar(&edgeType, "type", "", typeFlagHelp)
	_ = cmd.MarkFlagRequired("from")
	_ = cmd.MarkFlagRequired("to")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}
