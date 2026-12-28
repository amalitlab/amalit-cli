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

// edgeUpdateDTO is the --json shape of `edge update`: the edge as before, plus the warnings
// the server filed on the save (cli#4533): its reverse-link warnings, the rest on stderr only
// (cli#4606). The key is absent when there is none, so an
// update the server did not warn about prints exactly what it did.
type edgeUpdateDTO struct {
	edgeDTO
	Warnings []cmdutil.WarningDTO `json:"warnings,omitempty"`
}

// updateEdgeField is the mutation field its warnings are filed under.
const updateEdgeField = "updateEdge"

func newCmdUpdate(f *cmdutil.Factory) *cobra.Command {
	var (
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
		Use:   "update <edge-id>",
		Short: "Change an edge's name, type, description or automation settings",
		Long: `Change one edge, named by its edge id (the EDGE-ID column of
amalit edge list <node>, or node get --json). Only the fields you pass change;
everything else stays as it was. The two nodes it links cannot be changed:
to point a link elsewhere, edge rm it and edge create a new one.

To undo a setting:
  --runnable=false     the edge is no longer runnable
  --description ""     empties the description
  --condition null     removes the condition, so the edge always applies
  --data null          removes the stored data

--type sets the edge's type (see edge create --help); left off, the stored type
stays as it is. There is no way to clear it back to relation except
--type relation. Nothing routes on the type yet.

--name changes only the displayed name; the edge keeps its loc (and so its
URN). --loc changes the loc. The automation settings (--runnable,
--priority, --condition, --data) mean the same as in edge create --help.
On success it prints the link and its id, like edge create.

With --json the edge also carries sourceEdgeSetSeq: the starting node's edge-set
marker after this save. A node read (amalit node get --json) whose edgeSetSeq is
at least as large reflects this edge. 0 is a real marker; null means the edge is
held in another memory than its starting node or the server is older than the
marker, and a client given null re-reads the node's edges.`,
		Example: `  amalit edge update 019f0c2a5e7b7d3e9a1c4b6d8e0f2a35 --name complements
  amalit edge update 019f0c2a5e7b7d3e9a1c4b6d8e0f2a35 --priority 10
  amalit edge update 019f0c2a5e7b7d3e9a1c4b6d8e0f2a35 --runnable=false --condition null`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := cmd.Flags().Changed
			if !changed("name") && !changed("loc") && !changed("description") && !changed("runnable") &&
				!changed("priority") && !changed("condition") && !changed("data") && !changed("type") {
				return exitcode.Newf(exitcode.Usage, "nothing to update — pass at least one field flag")
			}

			typeArg, err := typeFlagArg(cmd, edgeType)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}

			var nameArg, locArg, descArg *string
			if changed("name") {
				nameArg = &name
			}
			if changed("loc") {
				locArg = &loc
			}
			if changed("description") {
				descArg = &description
			}
			var runnableArg *bool
			if changed("runnable") {
				runnableArg = &runnable
			}
			var priorityArg *int
			if changed("priority") {
				priorityArg = &priority
			}
			var conditionArg, dataArg *json.RawMessage
			if changed("condition") {
				if conditionArg, err = parseJSONFlag("condition", condition); err != nil {
					return err
				}
			}
			if changed("data") {
				if dataArg, err = parseJSONFlag("data", data); err != nil {
					return err
				}
			}

			// Only a warning filed under updateEdgeField is shown (cli#4533).
			ctx, sink := api.WithWarningSinkForFields(cmd.Context(), updateEdgeField)
			e, err := api.UpdateEdgeWithMarker(ctx, client, args[0], nameArg, locArg, descArg, runnableArg, priorityArg, conditionArg, dataArg, typeArg)
			if err != nil {
				return api.MapError(err)
			}
			if e == nil {
				return exitcode.Newf(exitcode.Error, "updateEdge returned no edge")
			}
			dto := edgeUpdateDTO{edgeDTO: edgeDTOFrom(e), Warnings: cmdutil.ReverseLinkWarnings(sink.For(updateEdgeField))}
			err = output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				t := output.NewTable(w)
				t.Row("✓ updated", output.SafeCell(dto.SourceLoc+" → "+dto.TargetLoc), output.SafeCell("("+cmdutil.EdgeDisplay(e.Name, e.Loc)+")"), output.SafeCell(dto.ID))
				return t.Flush()
			})
			// After the receipt, in both modes, and even when writing it failed: the edge is already updated.
			// stderr gets every warning of updateEdge, --json the reverse-link ones (cli#4606).
			cmdutil.WriteWarnings(f, ownWarnings(sink, updateEdgeField))
			return err
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new relationship name")
	cmd.Flags().StringVar(&loc, "loc", "", "new edge loc")
	cmd.Flags().StringVar(&description, "description", "", "new description (\"\" empties it)")
	cmd.Flags().BoolVar(&runnable, "runnable", false, "automation: runnable or not (--runnable=false turns it off)")
	cmd.Flags().IntVar(&priority, "priority", 0, "automation: new order among the edges leaving one node; lower goes first")
	cmd.Flags().StringVar(&condition, "condition", "", "automation: new JSONLogic condition (null removes it)")
	cmd.Flags().StringVar(&data, "data", "", "new JSON value to store on the edge (null removes it)")
	cmd.Flags().StringVar(&edgeType, "type", "", typeFlagHelp)
	return cmd
}
