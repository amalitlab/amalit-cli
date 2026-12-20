package team

import (
	"fmt"
	"io"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/spf13/cobra"
)

// cli#4119: `team grant app-worker-list`, the read of an App's pre-fold App grant
// rows (appWorkerGrants, hadron-server#7219 / #7257; cor:agt:080:24).
//
// TRANSITIONAL. hadron-server#6159 retires the AppGrant record, its enum and this
// read. TODO(hadron-server#6159): delete this file, its query
// (app_worker_grants_4119.graphql), its registration in grant.go and its help
// and agentic-usage entries once the server has dropped it; until then a server
// that no longer has the read is reported, never traced.

// appWorkerGrantPage is the page size the read-to-the-end asks for (the server
// clamps at 200).
const appWorkerGrantPage = 200

// appWorkerGrantDTO is the stable --json shape of one pre-fold App grant row. It
// carries no state, active or allows field on purpose: only revokedAt tells a live
// row from a revoked one, and WORKERS_STAFF and APP_MEMBERS rows allow nothing
// either way (cor:agt:080:24, hadron-server#6241).
type appWorkerGrantDTO struct {
	ID        string  `json:"id"`
	AppID     string  `json:"appId"`
	WorkerID  string  `json:"workerId"`
	Name      string  `json:"name"`
	GrantedAt string  `json:"grantedAt"`
	RevokedAt *string `json:"revokedAt"`
}

type appWorkerGrantPageDTO struct {
	Items []appWorkerGrantDTO `json:"items"`
	Total int                 `json:"total"`
}

// appWorkerReadGone is what the server answers when the read (or one of its two
// types) is not there: the validator refusing exactly those names and nothing
// else. A mixed envelope is a real failure and maps as MapError does.
func appWorkerReadGone(err error) bool {
	return api.IsGraphQLValidationOnlyFor(err, "appWorkerGrants", "AppGrantName", "AppGrantState")
}

func newCmdTeamGrantAppWorkerList(f *cmdutil.Factory) *cobra.Command {
	var limit, offset int
	var name, state string
	cmd := &cobra.Command{
		Use:   "app-worker-list <app>",
		Short: "List an App's pre-fold App grant rows (transitional)",
		Long: `List the App grant rows of one App: the named AppGrant records
(TICKER_SUBSCRIBE_WORKERS, and the pre-fold WORKERS_STAFF and APP_MEMBERS), live
and revoked, newest first, as the person who manages it. <app> is an App ref
(hrn:app:<root>:<slug>, <root>:<slug> or an id). 'amalit team grant app-list'
lists the signed Grants; these rows are not signed Grants and are not listed there.

Each row is an App grant record: id, appId, workerId, name, grantedAt and
revokedAt. Only revokedAt tells a live row from a revoked one. WORKERS_STAFF and
APP_MEMBERS rows allow nothing, live or revoked, since staffing and App-member
changes moved to signed Grants (the workers.staff and app.members actions); a row
of either name is a leftover record, not a signed Grant, and it is not shown as
active or allowing. A live row is revoked with 'amalit team grant rm <holder-ref>
<name>', which reports it as the App grant it is.

By default every page is read to the end. --limit N reads one page of N at
--offset, and --limit 0 prints only the total. --name narrows to one grant name;
--state live or revoked narrows by revokedAt. --json returns {items:[],total:N}
(or {total:N} for --limit 0).

An empty page is not proof that the App has none. The server answers an empty
page, never an error, to a caller who does not manage the App, an outsider, a
worker session, an App key, a run, an impersonated session, and for an App that
does not exist: none are visible to you is all an empty page says.

TRANSITIONAL: this read goes away when the server retires the App grant record
(the folded App grants change). A server that no longer has it is reported as
such, with no error trace.`,
		Example: "  amalit team grant app-worker-list acme.com:eng\n  amalit team grant app-worker-list acme.com:eng --name WORKERS_STAFF --state live --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.TrimSpace(args[0])
			if ref == "" {
				return exitcode.Newf(exitcode.Usage, "the App is required")
			}
			if limit < -1 || offset < 0 || offset > 2147483647 {
				return exitcode.Newf(exitcode.Usage, "--limit takes 0 or more and --offset takes 0..2147483647")
			}
			byPage := cmd.Flags().Changed("limit")
			if !byPage && cmd.Flags().Changed("offset") {
				return exitcode.Newf(exitcode.Usage, "--offset needs --limit: without it every page is read from the start")
			}
			var nameArg *gen.AppGrantName
			if name != "" {
				n := gen.AppGrantName(strings.ToUpper(strings.TrimSpace(name)))
				if !appGrantNameKnown(n) {
					return exitcode.Newf(exitcode.Usage, "--name %q is not an App grant name: use TICKER_SUBSCRIBE_WORKERS, WORKERS_STAFF or APP_MEMBERS", name)
				}
				nameArg = &n
			}
			var stateArg *gen.AppGrantState
			if state != "" {
				switch strings.ToLower(strings.TrimSpace(state)) {
				case "live":
					s := gen.AppGrantStateLive
					stateArg = &s
				case "revoked":
					s := gen.AppGrantStateRevoked
					stateArg = &s
				default:
					return exitcode.Newf(exitcode.Usage, "--state %q is not a state: use live or revoked", state)
				}
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			read := func(l, o int) (*gen.TeamAppWorkerGrantsResponse, error) {
				resp, e := gen.TeamAppWorkerGrants(cmd.Context(), client, ref, &l, &o, nameArg, stateArg)
				if e != nil {
					if appWorkerReadGone(e) {
						return nil, exitcode.Newf(exitcode.Error, "this server does not offer the App grant read (appWorkerGrants): it goes away with hadron-server#6159, which retires the App grant records; use 'amalit team grant app-list' for the signed Grants")
					}
					return nil, api.MapError(e)
				}
				if resp == nil || resp.AppWorkerGrants == nil {
					return nil, exitcode.Newf(exitcode.Error, "server returned no App grants page")
				}
				return resp, nil
			}
			if byPage && limit == 0 {
				resp, e := read(0, offset)
				if e != nil {
					return e
				}
				return output.Write(f.IOStreams, f.JSON, struct {
					Total int `json:"total"`
				}{resp.AppWorkerGrants.Total}, func(w io.Writer) error { _, e := fmt.Fprintf(w, "total: %d\n", resp.AppWorkerGrants.Total); return e })
			}
			dto := appWorkerGrantPageDTO{Items: []appWorkerGrantDTO{}}
			collect := func(resp *gen.TeamAppWorkerGrantsResponse) {
				dto.Total = resp.AppWorkerGrants.Total
				for _, g := range resp.AppWorkerGrants.Items {
					if g == nil {
						continue
					}
					row := appWorkerGrantDTO{ID: g.Id, Name: string(g.Name), GrantedAt: g.GrantedAt, RevokedAt: g.RevokedAt}
					row.AppID, row.WorkerID = g.App.Id, g.Worker.Id
					dto.Items = append(dto.Items, row)
				}
			}
			if byPage {
				resp, e := read(limit, offset)
				if e != nil {
					return e
				}
				collect(resp)
			} else {
				for at := 0; ; {
					resp, e := read(appWorkerGrantPage, at)
					if e != nil {
						return e
					}
					n := len(resp.AppWorkerGrants.Items)
					collect(resp)
					at += n
					if n == 0 || at >= resp.AppWorkerGrants.Total {
						break
					}
				}
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return writeAppWorkerGrants(w, dto, offset, byPage) })
		},
	}
	fl := cmd.Flags()
	fl.IntVar(&limit, "limit", 20, "read one page of this size; 0 prints only the total (without it every page is read to the end)")
	fl.IntVar(&offset, "offset", 0, "with --limit, the page start, 0..2147483647")
	fl.StringVar(&name, "name", "", "only this grant name: TICKER_SUBSCRIBE_WORKERS, WORKERS_STAFF or APP_MEMBERS")
	fl.StringVar(&state, "state", "", "only live rows (no revokedAt) or revoked rows: live or revoked")
	return cmd
}

func appGrantNameKnown(n gen.AppGrantName) bool {
	for _, k := range gen.AllAppGrantName {
		if k == n {
			return true
		}
	}
	return false
}

// writeAppWorkerGrants prints the table and the notes that keep a row from
// reading as a signed Grant or as active. An empty page says only that none are
// visible to this caller: the server gives the same page to a non-manager.
func writeAppWorkerGrants(w io.Writer, dto appWorkerGrantPageDTO, offset int, byPage bool) error {
	if len(dto.Items) == 0 {
		if dto.Total > 0 {
			if byPage && offset >= dto.Total {
				_, e := fmt.Fprintf(w, "No rows on this page: offset %d is past the end of %d App grant rows.\n", offset, dto.Total)
				return e
			}
			_, e := fmt.Fprintf(w, "No rows on this page: the server counted %d App grant rows but returned none (offset %d).\n", dto.Total, offset)
			return e
		}
		_, e := fmt.Fprintln(w, "No rows on this page: none are visible to you. Only a person who manages this App sees its App grant rows; the server answers the same empty page to everyone else and for an App that does not exist.")
		return e
	}
	table := output.NewTable(w, "ID", "APP", "WORKER", "NAME", "GRANTED", "REVOKED")
	for _, g := range dto.Items {
		revoked := "-"
		if g.RevokedAt != nil {
			revoked = *g.RevokedAt
		}
		table.Row(output.SafeCell(g.ID), output.SafeCell(g.AppID), output.SafeCell(g.WorkerID), output.SafeCell(g.Name), output.SafeCell(g.GrantedAt), output.SafeCell(revoked))
	}
	if e := table.Flush(); e != nil {
		return e
	}
	if _, e := fmt.Fprintf(w, "total: %d\n", dto.Total); e != nil {
		return e
	}
	_, e := fmt.Fprintln(w, "These are App grant records, not a signed Grant. WORKERS_STAFF and APP_MEMBERS rows allow nothing, live or revoked; only REVOKED tells a live row from a revoked one. This read goes away with hadron-server#6159.")
	return e
}
