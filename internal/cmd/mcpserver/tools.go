package mcpserver

import (
	"context"
	"encoding/json"
	"io"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/pagedread"
)

// mcpToolDTO is the stable --json shape for one advertised tool.
type mcpToolDTO struct {
	Name        string           `json:"name"`
	Description *string          `json:"description"`
	RunToolName string           `json:"runToolName"`
	InputSchema *json.RawMessage `json:"inputSchema,omitempty"`
}

func newCmdTools(f *cmdutil.Factory) *cobra.Command {
	var pf pagedread.Flags
	cmd := &cobra.Command{
		Use:   "tools <id>",
		Short: "List the tools a registered MCP server advertises",
		Long: `List the live tools an MCP server advertises, as admitted by its registry row
(allowlist + name grammar applied). The runToolName (mcp__<slug>__<tool>) is
what you declare in a node's data.tools. This makes a live tools/list call to
the external server.

The list is read to its end unless you pass --limit or --offset, which read one
page; then the output ends with "showing N of T" when the page holds fewer rows than the total (--limit 0 prints the total alone) and, when more follow, the --offset
that continues, and --json is {items, total, hasMore}. Tools come in name
order, a repeated name once. The total counts only the tools a run could call
(the allowlist and the name grammar applied), not everything the server
advertises. Every request makes its own live tools/list call, so two pages can
come from different replies and a server whose tools changed meanwhile can
miss or repeat one (the read to the end says so on stderr); --limit 200 reads
up to 200 tools in one call. A server older than 0.130.0 has no paged read and
refuses.`,
		Example: `  amalit mcp-server tools mcp_123 --json
  amalit mcp-server tools mcp_123 --limit 50 --offset 50`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			limit, offset, paged, err := pf.Resolve(cmd)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			fetch := func(ctx context.Context, limit, offset *int) (pagedread.Page[mcpToolDTO], error) {
				resp, err := gen.McpServerToolsPage(ctx, client, args[0], limit, offset)
				if err != nil {
					return pagedread.Page[mcpToolDTO]{}, pagedread.RefuseOlder(err, "mcpServerToolsPage", "0.130.0")
				}
				// The page is null for a missing server or a non-member caller: distinct
				// from a real, empty tool set, and not-found on any page (consistent
				// with get/update/delete).
				if resp == nil || resp.McpServerToolsPage == nil {
					return pagedread.Page[mcpToolDTO]{}, exitcode.Newf(exitcode.NotFound, "MCP server not found (the id given is not shown)")
				}
				pg := resp.McpServerToolsPage
				p := pagedread.Page[mcpToolDTO]{Items: []mcpToolDTO{}, Total: pg.Total, HasMore: pg.HasMore}
				for _, t := range pg.Items {
					if t == nil {
						return pagedread.Page[mcpToolDTO]{}, exitcode.Newf(exitcode.Unavailable, "server returned a null tool row")
					}
					p.Items = append(p.Items, mcpToolDTO{Name: t.Name, Description: t.Description, RunToolName: t.RunToolName, InputSchema: t.InputSchema})
				}
				return p, nil
			}
			table := func(w io.Writer, tools []mcpToolDTO) error {
				table := output.NewTable(w, "TOOL", "RUN-TOOL-NAME", "DESCRIPTION")
				for _, t := range tools {
					table.Row(output.SafeCell(t.Name), output.SafeCell(t.RunToolName), output.SafeCell(output.Dash(t.Description)))
				}
				return table.Flush()
			}
			if !paged {
				tools, err := pagedread.ReadAll(cmd.Context(), fetch, func(t mcpToolDTO) string { return t.Name }, f.IOStreams.ErrOut, "the MCP server's")
				if err != nil {
					return err
				}
				return output.Write(f.IOStreams, f.JSON, tools, func(w io.Writer) error { return table(w, tools) })
			}
			p, err := fetch(cmd.Context(), limit, offset)
			if err != nil {
				return err
			}
			return output.Write(f.IOStreams, f.JSON, p, func(w io.Writer) error {
				if !pagedread.CountOnly(limit) {
					if err := table(w, p.Items); err != nil {
						return err
					}
				}
				return pagedread.Footer(w, len(p.Items), p.Total, p.HasMore, pagedread.Start(offset), "tools a run could call", limit)
			})
		},
	}
	pf.Add(cmd, "tools")
	return cmd
}
