package team

import (
	"encoding/json"
	"fmt"
	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/spf13/cobra"
	"io"
	"strings"
)

type sessionWorkItemDTO struct {
	NodeID     string           `json:"nodeId"`
	SessionID  string           `json:"sessionId"`
	WorkerID   *string          `json:"workerId"`
	WorkerName string           `json:"workerName"`
	Tool       string           `json:"tool"`
	Kind       string           `json:"kind"`
	Ref        string           `json:"ref"`
	Action     string           `json:"action"`
	At         string           `json:"at"`
	Model      *string          `json:"model"`
	Detail     *json.RawMessage `json:"detail"`
}
type sessionWorkPageDTO struct {
	Total int                  `json:"total"`
	Items []sessionWorkItemDTO `json:"items"`
}

func newCmdSessionWorkItems(f *cmdutil.Factory) *cobra.Command {
	var worker string
	var limit, offset int
	var sortFlag []string
	cmd := &cobra.Command{
		Use: "work-items --worker <ref> [--sort <field[:asc|desc]>] [--limit <n>] [--offset <n>]", Short: "Read one worker's worklog, including retired workers",
		Long: `Read one worker's recorded work in the team App. The server resolves its
name within the App, id or URN, including retired workers. Retirement ends a
casting, not its history. It reads the worklog directly, not the roster or each session.
A ref that resolves to nothing readable returns an empty page, not an
existence error: no rows does not prove the worker exists or never worked.

App scope comes from --app, the App context, or this worktree's binding.
One server page is returned (default 50); --limit 0 asks for a count only.
JSON is {total, items}; total is the server's count under the worker filter.
Use the returned row count to advance --offset. A refusal never retries
without the worker filter.

--sort field[:asc|desc] orders the rows by action, at, kind, model or tool;
repeat it or comma-separate it (--sort kind,at:desc) and the keys break ties
in the order given. A row with no value for a text key sorts last either way.
The server orders the rows and its answer is shown unchanged; a repeated field
is the server's refusal. It needs a server that has the sort argument; an older
one refuses it. Without --sort no sort is sent.`,
		Example: "  amalit team session work-items --worker Iris --app acme.com:eng-team --json\n  # count only\n  amalit team session work-items --worker Iris --app acme.com:eng-team --limit 0\n  # newest first, then by kind\n  amalit team session work-items --worker Iris --app acme.com:eng-team --sort at:desc,kind",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(worker) == "" {
				return exitcode.Newf(exitcode.Usage, "--worker is required and must not be empty")
			}
			if limit < 0 || offset < 0 {
				return exitcode.Newf(exitcode.Usage, "--limit and --offset must be non-negative")
			}
			sortKeys, err := cmdutil.ParseSortFlag(sortFlag, workItemSortFields())
			if err != nil {
				return err
			}
			var sortInputs []*gen.TeamWorkItemSortInput
			for _, k := range sortKeys {
				sortInputs = append(sortInputs, &gen.TeamWorkItemSortInput{Field: gen.TeamWorkItemSortField(k.Field), Direction: k.Direction})
			}
			b, err := readBindingOrNilWithApp(cmd.Context(), f)
			if err != nil {
				return err
			}
			scope, err := resolveTeamAppScope(cmd.Context(), f, b)
			if err != nil {
				return err
			}
			c, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			var total int
			var rows []gen.TeamWorkItemFields
			if len(sortInputs) == 0 {
				r, err := gen.TeamWorkItemsByWorker(cmd.Context(), c, scope.Ref, worker, nil, nil, nil, nil, &limit, &offset)
				if err != nil {
					return api.MapError(err)
				}
				if r == nil || r.TeamWorkItems == nil {
					return exitcode.Newf(exitcode.Error, "server returned no work-items page")
				}
				total = r.TeamWorkItems.Total
				if rows, err = collectWorkItemRows(r.TeamWorkItems.Items, func(i *gen.TeamWorkItemsByWorkerTeamWorkItemsTeamWorkItemsPageItemsTeamWorkItem) gen.TeamWorkItemFields {
					return i.TeamWorkItemFields
				}); err != nil {
					return err
				}
			} else {
				// Sorted: the twin document carries `sort`, so a server that predates the
				// argument refuses it and the refusal is shown. The rows stay in the
				// server's order (cli#4126).
				r, err := gen.TeamWorkItemsByWorkerSorted(cmd.Context(), c, scope.Ref, worker, &limit, &offset, sortInputs)
				if err != nil {
					return api.MapError(err)
				}
				if r == nil || r.TeamWorkItems == nil {
					return exitcode.Newf(exitcode.Error, "server returned no work-items page")
				}
				total = r.TeamWorkItems.Total
				if rows, err = collectWorkItemRows(r.TeamWorkItems.Items, func(i *gen.TeamWorkItemsByWorkerSortedTeamWorkItemsTeamWorkItemsPageItemsTeamWorkItem) gen.TeamWorkItemFields {
					return i.TeamWorkItemFields
				}); err != nil {
					return err
				}
			}
			dto := sessionWorkPageDTO{Total: total, Items: []sessionWorkItemDTO{}}
			for _, v := range rows {
				dto.Items = append(dto.Items, sessionWorkItemDTO{NodeID: v.NodeId, SessionID: v.SessionId, WorkerID: v.WorkerId, WorkerName: v.WorkerName, Tool: v.Tool, Kind: v.Kind, Ref: v.Ref, Action: v.Action, At: v.At, Model: v.Model, Detail: v.Detail})
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if _, err := fmt.Fprintf(w, "app: %s (%s)\n", output.SafeCell(scope.Ref), scope.Source); err != nil {
					return err
				}
				t := output.NewTable(w, "WORKER", "KIND", "REF", "ACTION", "AT", "SESSION")
				for _, v := range dto.Items {
					t.Row(output.SafeCell(v.WorkerName), output.SafeCell(v.Kind), output.SafeCell(v.Ref), output.SafeCell(v.Action), output.SafeCell(v.At), output.SafeCell(v.SessionID))
				}
				if err := t.Flush(); err != nil {
					return err
				}
				_, err := fmt.Fprintf(w, "%d returned; %d total\n", len(dto.Items), dto.Total)
				return err
			})
		}}
	cmd.Flags().StringVar(&worker, "worker", "", "worker name within the App, id or URN; retired workers are included")
	cmd.Flags().IntVar(&limit, "limit", 50, "maximum rows on this server page (0 is count only)")
	cmd.Flags().IntVar(&offset, "offset", 0, "matching rows to skip")
	cmd.Flags().StringArrayVar(&sortFlag, "sort", nil, "order by field[:asc|desc], repeatable or comma-separated; fields: "+strings.Join(workItemSortFields(), ", ")+" (unset: the server's order)")
	return cmd
}

// collectWorkItemRows copies a page's rows into the shared fragment type. The
// plain and sorted documents generate distinct item types, so the caller names
// the fragment accessor; a null row is refused, never skipped (cli#4228).
func collectWorkItemRows[T any](items []*T, fields func(*T) gen.TeamWorkItemFields) ([]gen.TeamWorkItemFields, error) {
	var rows []gen.TeamWorkItemFields
	for _, row := range items {
		if row == nil {
			return nil, exitcode.Newf(exitcode.Error, "server returned an empty work-item row")
		}
		rows = append(rows, fields(row))
	}
	return rows, nil
}

// workItemSortFields lists the keys of the generated TeamWorkItemSortField enum.
func workItemSortFields() []string {
	out := make([]string, 0, len(gen.AllTeamWorkItemSortField))
	for _, f := range gen.AllTeamWorkItemSortField {
		out = append(out, string(f))
	}
	return out
}
