package team

import (
	"context"
	"fmt"
	"io"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// hostWorkerViewMissing is the plain "not available" line for a server that predates the read
// (hadron-server#6367 / PR #6664): it rejects the hostWorkerView document itself
// (GRAPHQL_VALIDATION_FAILED) before execution (amalit-cli#3959).
const hostWorkerViewMissing = "this server has no hostWorkerView, so `team host workers` is not available on it (it is older than hadron-server#6664)"

// hostWorkerPlacedDTO is a host the platform placed a worker on. refreshedAt is null for a placed
// host that never registered; it is carried as returned, never derived.
type hostWorkerPlacedDTO struct {
	HostID      string  `json:"hostId"`
	Label       string  `json:"label"`
	Workdir     string  `json:"workdir"`
	Family      string  `json:"family"`
	Live        bool    `json:"live"`
	RefreshedAt *string `json:"refreshedAt"`
	LostAt      *string `json:"lostAt"`
}

// hostWorkerRegisteredDTO is a host whose registration lists the worker without a placement. It has
// no workdir, and its refreshedAt is never null.
type hostWorkerRegisteredDTO struct {
	HostID      string  `json:"hostId"`
	Label       string  `json:"label"`
	Family      string  `json:"family"`
	Live        bool    `json:"live"`
	RefreshedAt string  `json:"refreshedAt"`
	LostAt      *string `json:"lostAt"`
}

// hostWorkerRowDTO is one worker of the App with the hosts that run it. The two host lists are cut
// by the server at 50; the totals are the real counts and the truncated flags say a list was cut.
type hostWorkerRowDTO struct {
	WorkerID                string                    `json:"workerId"`
	WorkerName              string                    `json:"workerName"`
	WorkerURN               *string                   `json:"workerUrn"`
	PlacedHosts             []hostWorkerPlacedDTO     `json:"placedHosts"`
	PlacedHostsTotal        int                       `json:"placedHostsTotal"`
	PlacedHostsTruncated    bool                      `json:"placedHostsTruncated"`
	RegisteredOnly          []hostWorkerRegisteredDTO `json:"registeredOnly"`
	RegisteredOnlyTotal     int                       `json:"registeredOnlyTotal"`
	RegisteredOnlyTruncated bool                      `json:"registeredOnlyTruncated"`
}

// hostWorkerPageDTO is `team host workers --json` in single-page mode only (the same envelope as
// `team host list`); the default drain keeps the bare array of rows.
type hostWorkerPageDTO struct {
	Items      []hostWorkerRowDTO `json:"items"`
	Total      int                `json:"total"`
	HasMore    bool               `json:"hasMore"`
	Offset     int                `json:"offset"`
	Limit      int                `json:"limit"`
	Served     int                `json:"served"`
	NextOffset *int               `json:"nextOffset"`
}

type pagedHostWorkerRow = gen.HostWorkerViewHostWorkerViewHostWorkerViewPageItemsHostWorkerViewRow

func hostWorkerRowDTOFrom(r *pagedHostWorkerRow) hostWorkerRowDTO {
	dto := hostWorkerRowDTO{
		WorkerID: r.WorkerId, WorkerName: r.WorkerName, WorkerURN: r.WorkerUrn,
		PlacedHosts: []hostWorkerPlacedDTO{}, PlacedHostsTotal: r.PlacedHostsTotal, PlacedHostsTruncated: r.PlacedHostsTruncated,
		RegisteredOnly: []hostWorkerRegisteredDTO{}, RegisteredOnlyTotal: r.RegisteredOnlyTotal, RegisteredOnlyTruncated: r.RegisteredOnlyTruncated,
	}
	for _, h := range r.PlacedHosts {
		if h == nil {
			continue
		}
		dto.PlacedHosts = append(dto.PlacedHosts, hostWorkerPlacedDTO{HostID: h.HostId, Label: h.Label, Workdir: h.Workdir, Family: h.Family, Live: h.Live, RefreshedAt: h.RefreshedAt, LostAt: h.LostAt})
	}
	for _, h := range r.RegisteredOnly {
		if h == nil {
			continue
		}
		dto.RegisteredOnly = append(dto.RegisteredOnly, hostWorkerRegisteredDTO{HostID: h.HostId, Label: h.Label, Family: h.Family, Live: h.Live, RefreshedAt: h.RefreshedAt, LostAt: h.LostAt})
	}
	return dto
}

// hostStateCell says what the returned live, lostAt and refreshedAt mean, without guessing why. Four
// states stay apart: live; lost (with its time); a window that passed with no lost stamp (live false,
// lostAt null); and a placed host that never registered (refreshedAt null too).
func hostStateCell(live bool, lostAt, refreshedAt *string, refreshedMayBeNull bool) string {
	switch {
	case live:
		return "live"
	case lostAt != nil:
		return "lost " + *lostAt
	case refreshedMayBeNull && refreshedAt == nil:
		return "not live, never registered"
	default:
		return "not live, window passed, no lost time"
	}
}

func timeCell(t *string) string {
	if t == nil {
		return "—"
	}
	return *t
}

// writeHostWorkerRows renders the rows: per worker, the placed hosts and, apart, the hosts that list
// the worker without a placement. A cut list says so with its real total.
func writeHostWorkerRows(w io.Writer, rows []hostWorkerRowDTO) error {
	for i, r := range rows {
		if i > 0 {
			if _, err := fmt.Fprintln(w); err != nil {
				return err
			}
		}
		head := output.SafeCell(r.WorkerName)
		if r.WorkerURN != nil && *r.WorkerURN != "" {
			head += "  " + output.SafeCell(*r.WorkerURN)
		}
		if _, err := fmt.Fprintf(w, "worker: %s\n", head); err != nil {
			return err
		}
		if err := writeHostList(w, "placed", len(r.PlacedHosts), r.PlacedHostsTotal, r.PlacedHostsTruncated); err != nil {
			return err
		}
		if len(r.PlacedHosts) > 0 {
			t := output.NewTable(w, "HOST", "LABEL", "FAMILY", "WORKDIR", "STATE", "REFRESHED")
			for _, h := range r.PlacedHosts {
				t.Row(output.SafeCell(h.HostID), output.SafeCell(h.Label), output.SafeCell(h.Family), output.SafeCell(h.Workdir), output.SafeCell(hostStateCell(h.Live, h.LostAt, h.RefreshedAt, true)), output.SafeCell(timeCell(h.RefreshedAt)))
			}
			if err := t.Flush(); err != nil {
				return err
			}
		}
		if err := writeHostList(w, "lists the worker, no placement", len(r.RegisteredOnly), r.RegisteredOnlyTotal, r.RegisteredOnlyTruncated); err != nil {
			return err
		}
		if len(r.RegisteredOnly) > 0 {
			t := output.NewTable(w, "HOST", "LABEL", "FAMILY", "STATE", "REFRESHED")
			for _, h := range r.RegisteredOnly {
				ra := h.RefreshedAt
				t.Row(output.SafeCell(h.HostID), output.SafeCell(h.Label), output.SafeCell(h.Family), output.SafeCell(hostStateCell(h.Live, h.LostAt, &ra, false)), output.SafeCell(h.RefreshedAt))
			}
			if err := t.Flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeHostList prints one list's heading with its real total, and says when the server cut it.
func writeHostList(w io.Writer, name string, shown, total int, truncated bool) error {
	switch {
	case truncated:
		_, err := fmt.Fprintf(w, "  %s: %d of %d shown (list cut by the server)\n", name, shown, total)
		return err
	default:
		_, err := fmt.Fprintf(w, "  %s: %d\n", name, total)
		return err
	}
}

// readAllHostWorkers drains the read 20 rows at a time through hasMore. An older server's rejection
// of the document is returned raw so the caller can name it.
func readAllHostWorkers(ctx context.Context, client graphql.Client, appRef string) ([]hostWorkerRowDTO, error) {
	size := api.InventoryPageSize
	rows, err := api.CollectHasMore(func(pageOffset int) ([]*pagedHostWorkerRow, int, bool, error) {
		resp, err := gen.HostWorkerView(ctx, client, appRef, &size, &pageOffset)
		if err != nil {
			return nil, 0, false, err
		}
		if resp == nil || resp.HostWorkerView == nil {
			return nil, 0, false, exitcode.Newf(exitcode.Error, "server returned no host worker view")
		}
		return resp.HostWorkerView.Items, resp.HostWorkerView.Total, resp.HostWorkerView.HasMore, nil
	}, func(r *pagedHostWorkerRow) *string {
		if r == nil {
			return nil
		}
		return &r.WorkerId
	})
	if err != nil {
		return nil, err
	}
	out := []hostWorkerRowDTO{}
	for _, r := range rows {
		if r == nil {
			continue
		}
		out = append(out, hostWorkerRowDTOFrom(r))
	}
	return out, nil
}

func newCmdTeamHostWorkers(f *cmdutil.Factory) *cobra.Command {
	var limit, offset int
	cmd := &cobra.Command{
		Use:   "workers",
		Short: "Show which host runs which worker, and which hosts are lost (read-only)",
		Long: `Show, per worker of the App, the hosts that run it and the hosts that merely
list it. The server joins the platform's placements to the hosts' own
registrations; this command shows what it returns and derives nothing.
Whoever reads the App's tasks and events may. The view is what the server
returns to the caller: a host key gets only the rows naming its own host, and
a key whose host:operate scope was revoked is refused (Forbidden, exit 8).

Each worker prints its URN as returned (nothing when the server returns none)
and two lists, each cut by the server at 50 hosts with its real total:
  placed                          the hosts the platform placed the worker on,
                                  with the worktree the placement names
  lists the worker, no placement  hosts whose registration lists the worker
                                  without a placement; the list also holds
                                  lapsed, lost and removed hosts, and the
                                  command does not guess which one a host is
The STATE column keeps four cases apart: live; lost (with the time the server
stamped); not live with no lost time (the host's window has passed and the
server has not stamped it); and not live, never registered (a placed host that
has no registration, so REFRESHED is also empty).

By default the whole view is read, 20 workers at a time. --limit or --offset
asks for ONE page instead: --limit N workers starting --offset M in (both
count from 0); the server serves a limit over 200 as 200 and --limit 0 asks
for the count alone. A one-page output says so and, while more exist, prints
the command that continues it. In single-page mode --json is an envelope
{items,total,hasMore,offset,limit,served,nextOffset}; the default keeps the
bare array of rows. On a server without the read the command says so and
exits with an error.`,
		Example: `  amalit team host workers --app acme.com:eng-team
  amalit team host workers --limit 10 --offset 10 --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 0 || offset < 0 {
				return exitcode.Newf(exitcode.Usage, "--limit and --offset must be 0 or more")
			}
			ctx := cmd.Context()
			b, err := readBindingOrNilWithApp(ctx, f)
			if err != nil {
				return err
			}
			scope, err := resolveTeamAppScope(ctx, f, b)
			if err != nil {
				return err
			}
			appLabel := lazyAppLabel(ctx, f, scope)
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("limit") || cmd.Flags().Changed("offset") {
				pageLimit := limit
				if !cmd.Flags().Changed("limit") {
					pageLimit = api.InventoryPageSize
				}
				resp, err := gen.HostWorkerView(ctx, client, scope.Ref, &pageLimit, &offset)
				if err != nil {
					if api.IsFrameworkValidationOnlyFor(err, "hostWorkerView") {
						return exitcode.Newf(exitcode.Error, "%s", hostWorkerViewMissing)
					}
					return api.MapError(err)
				}
				if resp == nil || resp.HostWorkerView == nil {
					return exitcode.Newf(exitcode.Error, "server returned no host worker view")
				}
				served := len(resp.HostWorkerView.Items)
				page := hostWorkerPageDTO{Items: []hostWorkerRowDTO{}, Total: resp.HostWorkerView.Total, HasMore: resp.HostWorkerView.HasMore, Offset: offset, Limit: pageLimit, Served: served}
				if page.HasMore && served > 0 {
					next := offset + served
					page.NextOffset = &next
				}
				for _, r := range resp.HostWorkerView.Items {
					if r == nil {
						continue
					}
					page.Items = append(page.Items, hostWorkerRowDTOFrom(r))
				}
				return output.Write(f.IOStreams, f.JSON, page, func(w io.Writer) error {
					if _, err := fmt.Fprintf(w, "app: %s\n", appLabel()); err != nil {
						return err
					}
					skips := ""
					if s := nullRowsSkipped(served, len(page.Items)); s != "" {
						skips = " (" + s + ")"
					}
					if len(page.Items) == 0 {
						if _, err := fmt.Fprintf(w, "no workers on this page (total %d%s)\n", page.Total, skips); err != nil {
							return err
						}
					} else {
						if err := writeHostWorkerRows(w, page.Items); err != nil {
							return err
						}
						if _, err := fmt.Fprintf(w, "page: %d of %d from offset %d%s\n", len(page.Items), page.Total, offset, skips); err != nil {
							return err
						}
					}
					if page.NextOffset == nil {
						return nil
					}
					hint := "continue: amalit team host workers"
					if f.ServerFlag != "" {
						hint += " --server " + cmdutil.ShellQuote(output.SafeCell(f.ServerFlag))
					}
					if f.AppFlag != "" {
						hint += " --app " + cmdutil.ShellQuote(output.SafeCell(f.AppFlag))
					}
					if cmd.Flags().Changed("limit") {
						hint += fmt.Sprintf(" --limit %d", limit)
					}
					_, err := fmt.Fprintf(w, "%s --offset %d\n", hint, *page.NextOffset)
					return err
				})
			}
			rows, err := readAllHostWorkers(ctx, client, scope.Ref)
			if err != nil {
				if api.IsFrameworkValidationOnlyFor(err, "hostWorkerView") {
					return exitcode.Newf(exitcode.Error, "%s", hostWorkerViewMissing)
				}
				return api.MapError(err)
			}
			return output.Write(f.IOStreams, f.JSON, rows, func(w io.Writer) error {
				if _, err := fmt.Fprintf(w, "app: %s\n", appLabel()); err != nil {
					return err
				}
				if len(rows) == 0 {
					_, err := fmt.Fprintln(w, "no workers placed on or listed by any host")
					return err
				}
				return writeHostWorkerRows(w, rows)
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "one page of N workers (default: the whole view, 20 at a time); 0 asks for the count alone")
	cmd.Flags().IntVar(&offset, "offset", 0, "start the page this many workers in (selects single-page mode)")
	return cmd
}
