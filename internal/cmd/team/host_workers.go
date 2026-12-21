package team

import (
	"context"
	"errors"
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

	// placedNulls and registeredNulls count null entries the server sent inside the two host lists and
	// the output skipped; the text says so (amalit-cli#4235 item 5). They are not part of --json.
	placedNulls     int
	registeredNulls int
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

// pagedHostWorkerRowNoUrn is the same row from the field-less document (a server without workerUrn).
type pagedHostWorkerRowNoUrn = gen.HostWorkerViewNoUrnHostWorkerViewHostWorkerViewPageItemsHostWorkerViewRow

// placedGetters and registeredGetters are what both generated documents' host types share, so the
// field copy is written once and null handling lives in mapHosts (amalit-cli#4272 F1).
type placedGetters interface {
	GetHostId() string
	GetLabel() string
	GetWorkdir() string
	GetFamily() string
	GetLive() bool
	GetRefreshedAt() *string
	GetLostAt() *string
}

type registeredGetters interface {
	GetHostId() string
	GetLabel() string
	GetFamily() string
	GetLive() bool
	GetRefreshedAt() string
	GetLostAt() *string
}

func placedDTO[H placedGetters](h H) hostWorkerPlacedDTO {
	return hostWorkerPlacedDTO{HostID: h.GetHostId(), Label: h.GetLabel(), Workdir: h.GetWorkdir(), Family: h.GetFamily(), Live: h.GetLive(), RefreshedAt: h.GetRefreshedAt(), LostAt: h.GetLostAt()}
}

func registeredDTO[H registeredGetters](h H) hostWorkerRegisteredDTO {
	return hostWorkerRegisteredDTO{HostID: h.GetHostId(), Label: h.GetLabel(), Family: h.GetFamily(), Live: h.GetLive(), RefreshedAt: h.GetRefreshedAt(), LostAt: h.GetLostAt()}
}

// mapHosts converts a host list, skipping null entries and counting them. The result is never nil.
// The generated lists are slices of pointers, and a null entry is a nil pointer: the element type is
// constrained to that, not to any comparable type.
func mapHosts[S, D any](in []*S, conv func(*S) D) ([]D, int) {
	out := []D{}
	nulls := 0
	for _, h := range in {
		if h == nil {
			nulls++
			continue
		}
		out = append(out, conv(h))
	}
	return out, nulls
}

func hostWorkerRowDTOFrom(r *pagedHostWorkerRow) hostWorkerRowDTO {
	dto := hostWorkerRowDTO{
		WorkerID: r.WorkerId, WorkerName: r.WorkerName, WorkerURN: r.WorkerUrn,
		PlacedHostsTotal: r.PlacedHostsTotal, PlacedHostsTruncated: r.PlacedHostsTruncated,
		RegisteredOnlyTotal: r.RegisteredOnlyTotal, RegisteredOnlyTruncated: r.RegisteredOnlyTruncated,
	}
	dto.PlacedHosts, dto.placedNulls = mapHosts(r.PlacedHosts, placedDTO)
	dto.RegisteredOnly, dto.registeredNulls = mapHosts(r.RegisteredOnly, registeredDTO)
	return dto
}

// hostWorkerRowDTOFromNoUrn is hostWorkerRowDTOFrom for the field-less document: the URN is null, as
// for a server that has the field and no URN to give.
func hostWorkerRowDTOFromNoUrn(r *pagedHostWorkerRowNoUrn) hostWorkerRowDTO {
	dto := hostWorkerRowDTO{
		WorkerID: r.WorkerId, WorkerName: r.WorkerName,
		PlacedHostsTotal: r.PlacedHostsTotal, PlacedHostsTruncated: r.PlacedHostsTruncated,
		RegisteredOnlyTotal: r.RegisteredOnlyTotal, RegisteredOnlyTruncated: r.RegisteredOnlyTruncated,
	}
	dto.PlacedHosts, dto.placedNulls = mapHosts(r.PlacedHosts, placedDTO)
	dto.RegisteredOnly, dto.registeredNulls = mapHosts(r.RegisteredOnly, registeredDTO)
	return dto
}

// hostStateText says what the returned live, lostAt and refreshedAt mean, without guessing why. Four
// states stay apart: live; lost (with its time); a window that passed with no lost stamp (live false,
// lostAt null); and a placed host that never registered (neverRegistered: refreshedAt null too).
func hostStateText(live bool, lostAt *string, neverRegistered bool) string {
	switch {
	case live:
		return "live"
	case lostAt != nil:
		return "lost " + *lostAt
	case neverRegistered:
		return "not live, never registered"
	default:
		return "not live, window passed, no lost time"
	}
}

// placedStateCell is the STATE of a placed host, whose refreshedAt is null when it never registered.
func placedStateCell(h hostWorkerPlacedDTO) string {
	return hostStateText(h.Live, h.LostAt, h.RefreshedAt == nil)
}

// registeredStateCell is the STATE of a host that lists the worker without a placement: it is a
// registration, so it has always registered.
func registeredStateCell(h hostWorkerRegisteredDTO) string {
	return hostStateText(h.Live, h.LostAt, false)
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
		if err := writeHostList(w, "placed", len(r.PlacedHosts), r.PlacedHostsTotal, r.PlacedHostsTruncated, r.placedNulls); err != nil {
			return err
		}
		if len(r.PlacedHosts) > 0 {
			t := output.NewTable(w, "HOST", "LABEL", "FAMILY", "WORKDIR", "STATE", "REFRESHED")
			for _, h := range r.PlacedHosts {
				t.Row(output.SafeCell(h.HostID), output.SafeCell(h.Label), output.SafeCell(h.Family), output.SafeCell(h.Workdir), output.SafeCell(placedStateCell(h)), output.SafeCell(timeCell(h.RefreshedAt)))
			}
			if err := t.Flush(); err != nil {
				return err
			}
		}
		if err := writeHostList(w, "lists the worker, no placement", len(r.RegisteredOnly), r.RegisteredOnlyTotal, r.RegisteredOnlyTruncated, r.registeredNulls); err != nil {
			return err
		}
		if len(r.RegisteredOnly) > 0 {
			t := output.NewTable(w, "HOST", "LABEL", "FAMILY", "STATE", "REFRESHED")
			for _, h := range r.RegisteredOnly {
				t.Row(output.SafeCell(h.HostID), output.SafeCell(h.Label), output.SafeCell(h.Family), output.SafeCell(registeredStateCell(h)), output.SafeCell(h.RefreshedAt))
			}
			if err := t.Flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeHostList prints one list's heading with its real total, says when the server cut it, and says
// when null entries were skipped inside it (the total still counts them).
func writeHostList(w io.Writer, name string, shown, total int, truncated bool, nulls int) error {
	note := ""
	if nulls > 0 {
		entries := "entries"
		if nulls == 1 {
			entries = "entry"
		}
		note = fmt.Sprintf(" (%d null %s skipped)", nulls, entries)
	}
	if truncated {
		_, err := fmt.Fprintf(w, "  %s: %d of %d shown (list cut by the server)%s\n", name, shown, total, note)
		return err
	}
	_, err := fmt.Fprintf(w, "  %s: %d%s\n", name, total, note)
	return err
}

// hostWorkerPage is one served page of the read. rows keeps a nil for each null item the server sent,
// so served-versus-shown stays countable and a drain's offset advances by what the server served.
type hostWorkerPage struct {
	rows    []*hostWorkerRowDTO
	total   int
	hasMore bool
}

// hostWorkerReader reads hostWorkerView. A server that has the read but not workerUrn (#7227 is later
// than #6367/#6664) rejects the document that asks for it; the reader then asks the field-less
// document, once, and keeps asking it, so a drain is one rejected try plus one request per page
// (amalit-cli#4235). The retry loses only the URN.
type hostWorkerReader struct {
	ctx        context.Context
	client     graphql.Client
	appRef     string
	withoutURN bool
}

// buildHostWorkerPage converts one served page, keeping a nil for each null item.
func buildHostWorkerPage[R any](items []*R, total int, hasMore bool, conv func(*R) hostWorkerRowDTO) hostWorkerPage {
	out := hostWorkerPage{total: total, hasMore: hasMore}
	for _, it := range items {
		if it == nil {
			out.rows = append(out.rows, nil)
			continue
		}
		dto := conv(it)
		out.rows = append(out.rows, &dto)
	}
	return out
}

func (r *hostWorkerReader) page(limit, offset int) (hostWorkerPage, error) {
	if !r.withoutURN {
		resp, err := gen.HostWorkerView(r.ctx, r.client, r.appRef, &limit, &offset)
		if err == nil {
			if resp == nil || resp.HostWorkerView == nil {
				return hostWorkerPage{}, errNoHostWorkerView
			}
			v := resp.HostWorkerView
			return buildHostWorkerPage(v.Items, v.Total, v.HasMore, hostWorkerRowDTOFrom), nil
		}
		if !api.IsFrameworkValidationOnlyFor(err, "workerUrn") {
			return hostWorkerPage{}, err
		}
		r.withoutURN = true
	}
	resp, err := gen.HostWorkerViewNoUrn(r.ctx, r.client, r.appRef, &limit, &offset)
	if err != nil {
		return hostWorkerPage{}, err
	}
	if resp == nil || resp.HostWorkerView == nil {
		return hostWorkerPage{}, errNoHostWorkerView
	}
	v := resp.HostWorkerView
	return buildHostWorkerPage(v.Items, v.Total, v.HasMore, hostWorkerRowDTOFromNoUrn), nil
}

var errNoHostWorkerView = exitcode.Newf(exitcode.Error, "server returned no host worker view")

// hostWorkersReadError turns a failed read into the command's error: a server that rejects the
// hostWorkerView document itself gets the plain not-available line, anything else its mapped error.
func hostWorkersReadError(err error) error {
	if errors.Is(err, errNoHostWorkerView) {
		return err
	}
	if api.IsFrameworkValidationOnlyFor(err, "hostWorkerView") {
		return exitcode.Newf(exitcode.Error, "%s", hostWorkerViewMissing)
	}
	return api.MapError(err)
}

// nonNilHostWorkerRows drops the null items of a page, in order.
func nonNilHostWorkerRows(rows []*hostWorkerRowDTO) []hostWorkerRowDTO {
	out := []hostWorkerRowDTO{}
	for _, r := range rows {
		if r != nil {
			out = append(out, *r)
		}
	}
	return out
}

// readAllHostWorkers drains the read 20 rows at a time through hasMore.
func readAllHostWorkers(r *hostWorkerReader) ([]hostWorkerRowDTO, error) {
	rows, err := api.CollectHasMore(func(pageOffset int) ([]*hostWorkerRowDTO, int, bool, error) {
		p, err := r.page(api.InventoryPageSize, pageOffset)
		return p.rows, p.total, p.hasMore, err
	}, func(row *hostWorkerRowDTO) *string {
		if row == nil {
			return nil
		}
		return &row.WorkerID
	})
	if err != nil {
		return nil, err
	}
	return nonNilHostWorkerRows(rows), nil
}

// writeHostWorkerPage renders one single-page read: the rows or the empty-page line, the null-row
// note and, when there is one, the command that continues it (built by the caller, which owns the
// flags it echoes). A server that says more exist but served nothing has no continue point; the text
// says so instead of ending silently (amalit-cli#4272 F12).
func writeHostWorkerPage(w io.Writer, appLabel string, page hostWorkerPageDTO, continueHint string) error {
	if _, err := fmt.Fprintf(w, "app: %s\n", appLabel); err != nil {
		return err
	}
	skips := nullRowsSkipped(page.Served, len(page.Items))
	if len(page.Items) == 0 {
		total := fmt.Sprintf("total %d", page.Total)
		if skips != "" {
			total += "; " + skips
		}
		if _, err := fmt.Fprintf(w, "no workers on this page (%s)\n", total); err != nil {
			return err
		}
	} else {
		if err := writeHostWorkerRows(w, page.Items); err != nil {
			return err
		}
		note := ""
		if skips != "" {
			note = " (" + skips + ")"
		}
		if _, err := fmt.Fprintf(w, "page: %d of %d from offset %d%s\n", len(page.Items), page.Total, page.Offset, note); err != nil {
			return err
		}
	}
	if page.NextOffset == nil {
		if page.HasMore {
			_, err := fmt.Fprintln(w, "the server reports more workers but served none on this page, so there is no offset to continue from")
			return err
		}
		return nil
	}
	_, err := fmt.Fprintf(w, "%s --offset %d\n", continueHint, *page.NextOffset)
	return err
}

// hostWorkersContinueHint is the command a single page's hint continues, with the flags the caller
// passed echoed.
func hostWorkersContinueHint(f *cmdutil.Factory, cmd *cobra.Command, limit int) string {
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
	return hint
}

// noteNoWorkerURN says on stderr, in text mode, that the server could not return worker URNs. A
// failed write to stderr is the command's failure like any other.
func noteNoWorkerURN(f *cmdutil.Factory, reader *hostWorkerReader) error {
	if !reader.withoutURN || f.JSON {
		return nil
	}
	_, err := fmt.Fprintln(f.IOStreams.ErrOut, "note: this server does not return worker URNs; showing workers without them")
	return err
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
the command that continues it. If the server says more exist but none is
served on the page, there is no offset to continue from: the output says so,
the exit status stays 0, and --json has hasMore true with nextOffset null. In
single-page mode --json is an envelope
{items,total,hasMore,offset,limit,served,nextOffset}; the default keeps the
bare array of rows. On a server without the read the command says so and
exits with an error; a server that has the read but not the worker URN is read
without it (the URN is then empty, and null in --json).`,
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
			reader := &hostWorkerReader{ctx: ctx, client: client, appRef: scope.Ref}
			if cmd.Flags().Changed("limit") || cmd.Flags().Changed("offset") {
				pageLimit := limit
				if !cmd.Flags().Changed("limit") {
					pageLimit = api.InventoryPageSize
				}
				p, err := reader.page(pageLimit, offset)
				if err != nil {
					return hostWorkersReadError(err)
				}
				if err := noteNoWorkerURN(f, reader); err != nil {
					return err
				}
				served := len(p.rows)
				page := hostWorkerPageDTO{Items: nonNilHostWorkerRows(p.rows), Total: p.total, HasMore: p.hasMore, Offset: offset, Limit: pageLimit, Served: served}
				if page.HasMore && served > 0 {
					next := offset + served
					page.NextOffset = &next
				}
				return output.Write(f.IOStreams, f.JSON, page, func(w io.Writer) error {
					return writeHostWorkerPage(w, appLabel(), page, hostWorkersContinueHint(f, cmd, limit))
				})
			}
			rows, err := readAllHostWorkers(reader)
			if err != nil {
				return hostWorkersReadError(err)
			}
			if err := noteNoWorkerURN(f, reader); err != nil {
				return err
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
