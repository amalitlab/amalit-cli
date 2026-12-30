package node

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

func newCmdMerge(f *cmdutil.Factory) *cobra.Command {
	var (
		memory       string
		into         string
		fields       []string
		deleteSource bool
		yes          bool
	)
	cmd := &cobra.Command{
		Use:   "merge <source-urn> | <loc> -m <memory> --into <target>",
		Short: "Merge (fold) one node into another",
		Long: `Fold a source node into a target node, returning the surviving target.
Name each node by its fully-qualified URN (hrn:node:<root>:<slug>:<loc>) or by a
bare <loc> with -m/--memory (which scopes BOTH the source and --into target), or
with the memory saved by memory set-active when -m is absent: a bare side takes it, a
URN side keeps its own memory.

By default every mergeable field folds in; restrict with repeated --field:

  CONTENT       concatenate source content after the target's (blank-line separated)
  ABSTRACT      concatenate source abstract after the target's (capped)
  DESCRIPTION   concatenate source description after the target's
  TAGS          union the tag sets (target order first)
  DATA          shallow-merge the data JSON (target wins on key collisions)
  PROPERTIES    shallow-merge the properties JSON (target wins)
  EDGES         re-point the source's incoming/outgoing edges onto the target

The source node is left in place unless you pass --delete-source, which
hard-removes it after a successful merge. The merge mutates the target (and,
with EDGES, re-points relationships), so it prompts for confirmation on a
terminal and requires --yes non-interactively.`,
		Example: `  amalit node merge hrn:node:acme.com:kb:findings:dup --into hrn:node:acme.com:kb:findings:canonical --yes
  amalit node merge findings:dup -m hrn:mem:acme.com:kb --into findings:canonical --field CONTENT --field EDGES --yes
  amalit node merge hrn:node:acme.com:kb:findings:dup --into hrn:node:acme.com:kb:findings:canonical --delete-source --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Validate flags before any network/auth so a bad combo is a usage
			// error, not an auth/transport failure. This comes before the saved-memory default so a missing
			// --into refuses without announcing a memory the command then does not use.
			if strings.TrimSpace(into) == "" {
				return exitcode.Newf(exitcode.Usage, "specify the surviving node with --into <urn> (or <loc> with -m)")
			}
			// Both endpoints are offered to the default: a bare --into takes the saved memory beside a qualified
			// source, and a qualified --into keeps its own (cli#4690).
			memory = cmdutil.MemoryOrActive(f, cmd, memory, args[0], into)
			include, err := cmdutil.ParseMergeFields(fields)
			if err != nil {
				return err
			}

			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			// -m scopes bare locs for both endpoints (mirrors `edge add`).
			// Resolve before confirming so a bad ref errors before the prompt
			// and the gate is only reached for a real merge (as `node rm` does).
			sourceRef, err := cmdutil.ResolveNodeRef(cmd, client, memory, args[0])
			if err != nil {
				return err
			}
			targetRef, err := cmdutil.ResolveNodeRef(cmd, client, memory, into)
			if err != nil {
				return err
			}

			// Merging mutates the target and can delete the source — gate it like
			// the other destructive/bulk-write commands.
			// A bare loc composes with the memory (-m or the saved one): say which (cli#1236).
			// Each side names the memory only when it composes with one: a bare source with a
			// qualified --into must not read as if the target were in the saved memory.
			src, dst := cmdutil.InMemory(args[0], memory, args[0]), cmdutil.InMemory(into, memory, into)
			prompt := fmt.Sprintf("About to merge %s into %s.", src, dst)
			if deleteSource {
				// --delete-source hard-removes the source — call out that it's
				// irreversible, matching the deletion prompts' wording.
				prompt = fmt.Sprintf("About to merge %s into %s and hard-delete the source. This cannot be undone.", src, dst)
			}
			if err := cmdutil.Confirm(f.IOStreams, yes, prompt); err != nil {
				return err
			}

			input := gen.MergeNodesInput{
				AuthoredWith: cmdutil.AuthoredWith(cmd.Context()),
				Source:       sourceRef,
				Target:       targetRef,
				Include:      include, // nil = every mergeable field
			}
			if deleteSource {
				input.DeleteSource = &deleteSource
			}
			resp, err := gen.MergeNodes(cmd.Context(), client, &input)
			if err != nil {
				return api.MapError(err)
			}
			// mergeNodes is declared Node! so a conformant server never returns
			// null without an error, but guard the deref rather than panic on a
			// misbehaving one.
			if resp == nil || resp.MergeNodes == nil {
				return exitcode.Newf(exitcode.Error, "merge returned no node")
			}
			dto := mergeNodesDTO(resp.MergeNodes)
			dto.LintWarnings = loadLintWarnings(cmd, client, dto.ID)
			written := writtenNodeDTO{nodeDTO: dto, Warnings: cmdutil.CollectedReverseLinkWarnings(cmd.Context())}
			return writeWithLint(f, written, dto.LintWarnings, func(w io.Writer) error {
				t := output.NewTable(w)
				t.Row("✓ merged", output.SafeCell(dto.Loc), output.SafeCell(dto.Name))
				return t.Flush()
			})
		},
	}
	cmd.Flags().StringVarP(&memory, "memory", "m", "", "memory (hrn:mem:<root>:<slug>) to resolve bare <loc> source/target against; defaults to the active memory (memory set-active)")
	cmd.Flags().StringVar(&into, "into", "", "the surviving target node (URN, or <loc> with -m)")
	cmd.Flags().StringArrayVar(&fields, "field", nil, "field to fold in (repeatable): CONTENT|ABSTRACT|DESCRIPTION|TAGS|DATA|PROPERTIES|EDGES (default: all)")
	cmd.Flags().BoolVar(&deleteSource, "delete-source", false, "hard-delete the source node after a successful merge")
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	enableLintWarnings(cmd)
	return cmd
}

func mergeNodesDTO(n *gen.MergeNodesMergeNodesNode) nodeDTO {
	return nodeDTO{
		ID:         n.Id,
		MemoryID:   n.MemoryId,
		Loc:        n.Loc,
		Name:       n.Name,
		NodeType:   n.NodeType,
		Tags:       n.Tags,
		Seq:        nil,
		IsRunnable: boolVal(n.IsRunnable),
		Role:       n.Role,
		UpdatedAt:  n.UpdatedAt,
	}
}
