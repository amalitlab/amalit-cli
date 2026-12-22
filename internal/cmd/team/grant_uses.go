package team

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/Khan/genqlient/graphql"
	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/spf13/cobra"
)

// cli#4348: `team grant uses <grant-id>` reads a grant's recorded uses and their
// notes (hadron-server#6518, cor:acl:140:03 and :05). The CLI adds no gate: the
// server fills `uses` for whoever may read them and gives everyone else the
// same empty page. The arm is picked by flag and never by falling back from an
// empty read to the other arm.

// grantUsesPageMax is the server's cap on one page of uses; a larger limit is
// lowered to it without a word, which is why the text prints how many came back.
const grantUsesPageMax = 200

// grantUsesScanPage is how many App grants one id-only page of the manager walk
// asks for (the appGrants page cap).
const grantUsesScanPage = 200

// The use and page DTOs are #4347's (grantUseDTO, grantUsesDTO): one --json shape for
// every read of a grant's uses.

func grantUseRowFrom(u *gen.GrantUseFields) grantUseDTO {
	return grantUseDTO{ID: u.Id, At: u.At, Detail: u.Detail, DetailBlankedAt: u.DetailBlankedAt, DetailBlankedByUserID: u.DetailBlankedByUserId,
		RunID: u.RunId, SessionID: u.SessionId, WorkerID: u.WorkerId}
}

// noteText says which of the three states a use is in: a note, a blanked one
// (with the time) or recorded without one. A note goes through SafeCell.
func (u grantUseDTO) noteText(manager bool) string {
	switch {
	case u.Detail != nil:
		return output.SafeCell(*u.Detail)
	case u.DetailBlankedAt != nil:
		s := "blanked " + output.SafeCell(*u.DetailBlankedAt)
		// Only a manager reads who blanked it; null there means the account was erased.
		if manager && u.DetailBlankedByUserID != nil {
			s += " by " + output.SafeCell(*u.DetailBlankedByUserID)
		}
		return s
	}
	return "recorded without a note"
}

func newCmdTeamGrantUses(f *cmdutil.Factory) *cobra.Command {
	var app string
	var mine bool
	var limit, offset int
	cmd := &cobra.Command{
		Use:   "uses <grant-id> [--app <app> | --mine]",
		Short: "List the recorded uses of a grant, and their notes",
		Long: `List the recorded uses of one grant, newest first, with the note each was
recorded with. This is where the event id comes from that 'amalit team grant
blank-use-note <event-id>' takes: a note that holds a secret is blanked there.

The arm is picked by flag, never by falling back from an empty read:

  no --app   you are a bound worker session reading one of its own grants (or its
             role agent's), through 'grant'. A grant that is missing or not
             visible to the worker is exit 4.
  --app      you are the person who manages <app> (hrn:app:<root>:<slug>,
             <root>:<slug> or an id). The server has no read of one grant by id
             for a manager, so the CLI lists the App's grants WITHOUT their uses
             until it finds <grant-id>, then reads that one grant's uses. An id
             the App does not list is exit 4. The person who holds the grant
             reads it with --mine.
  --mine     you are the person the grant names as holder (the platform lets a
             holder read its own grants' uses). The CLI walks your own list,
             the one 'amalit auth grants' prints, as the signed-in person and
             never as the worker binding, until it finds <grant-id>, then
             reads that one grant's uses. An id you do not hold is exit 4, the
             same as an unknown one. Cannot be combined with --app.

A note is one of three: the note text, "blanked <time>" (it was cleared; a
manager also sees who cleared it, and never anything for an erased account), or
"recorded without a note". Notes are shown through the safe-cell path, so tabs,
line breaks and terminal codes in one cannot reshape the output.

--limit and --offset page the USES, not the grants (default 20; the server lowers
a limit above 200 without saying so, so the text prints how many came back beside
the total; --limit 0 prints only the total). useCount is shown as the server sent it
and no conclusion is drawn from a difference.

An empty page is not proof that there are no uses: the server answers the same
empty page to a caller who may not read them and for a grant that has none. The
CLI adds no check of its own. --json prints {total, items}, each use with id, at,
detail, detailBlankedAt, detailBlankedByUserId, runId, sessionId and workerId (the
server's nulls kept; items is [] when empty).`,
		Example: "  amalit team grant uses <grant-id>\n  amalit team grant uses <grant-id> --app acme.com:eng --limit 50 --json\n  amalit team grant uses <grant-id> --mine",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return exitcode.Newf(exitcode.Usage, "the grant id is required")
			}
			if limit < 0 || offset < 0 || offset > 2147483647 {
				return exitcode.Newf(exitcode.Usage, "--limit takes 0 or more and --offset takes 0..2147483647")
			}
			if cmd.Flags().Changed("app") && strings.TrimSpace(app) == "" {
				return exitcode.Newf(exitcode.Usage, "--app needs a value; leave it out to read as the bound worker")
			}
			if mine && cmd.Flags().Changed("app") {
				return exitcode.Newf(exitcode.Usage, "--mine and --app pick different arms; give one")
			}
			manager := strings.TrimSpace(app) != ""
			var useCount int
			var page *grantUsesDTO
			var err error
			if mine {
				page, useCount, err = grantUsesAsHolder(cmd.Context(), f, id, limit, offset)
			} else if manager {
				page, useCount, err = grantUsesAsManager(cmd.Context(), f, strings.TrimSpace(app), id, limit, offset)
			} else {
				page, useCount, err = grantUsesAsWorker(cmd.Context(), f, id, limit, offset)
			}
			if err != nil {
				return err
			}
			return output.Write(f.IOStreams, f.JSON, page, func(w io.Writer) error {
				return writeGrantUses(w, page, useCount, manager, limit, offset)
			})
		},
	}
	cmd.Flags().StringVar(&app, "app", "", "read as the person who manages this App (hrn:app:<root>:<slug>, <root>:<slug> or an id); leave it out to read as the bound worker")
	cmd.Flags().BoolVar(&mine, "mine", false, "read as the person who holds the grant, from your own grants; leave it out to read as the bound worker")
	cmd.Flags().IntVar(&limit, "limit", 20, "how many uses to read, 0..200 (the server lowers a larger one); 0 prints only the total")
	cmd.Flags().IntVar(&offset, "offset", 0, "which use to start at, 0..2147483647 (pages the uses, not the grants)")
	return cmd
}

func grantUsesAsWorker(ctx context.Context, f *cmdutil.Factory, id string, limit, offset int) (*grantUsesDTO, int, error) {
	ctx, client, err := workerGrantClient(ctx, f)
	if err != nil {
		return nil, 0, err
	}
	resp, err := gen.TeamGrantUses(ctx, client, id, limit, offset)
	if err != nil {
		return nil, 0, api.MapError(err)
	}
	if resp == nil || resp.Grant == nil {
		return nil, 0, exitcode.Newf(exitcode.NotFound, "grant not found, or not visible to this worker-bound caller (the id given is not shown)")
	}
	page := &grantUsesDTO{Items: []grantUseDTO{}}
	// A null uses is an empty page (never a dereference); so is a null item skipped.
	if up := resp.Grant.Uses; up != nil {
		page.Total = up.Total
		for _, u := range up.Items {
			if u != nil {
				page.Items = append(page.Items, grantUseRowFrom(&u.GrantUseFields))
			}
		}
	}
	return page, resp.Grant.UseCount, nil
}

func grantUsesAsManager(ctx context.Context, f *cmdutil.Factory, appRef, id string, limit, offset int) (*grantUsesDTO, int, error) {
	client, err := f.GraphQLClient()
	if err != nil {
		return nil, 0, err
	}
	pos, err := findAppGrantPosition(ctx, client, appRef, id)
	if err != nil {
		return nil, 0, err
	}
	resp, err := gen.TeamAppGrantUses(ctx, client, appRef, pos, limit, offset)
	if err != nil {
		return nil, 0, api.MapError(err)
	}
	var row *gen.TeamAppGrantUsesAppGrantsGrantsPageItemsGrant
	if resp != nil && resp.AppGrants != nil && len(resp.AppGrants.Items) > 0 {
		row = resp.AppGrants.Items[0]
	}
	// The list can shift between the two reads: never print another grant's uses.
	if row == nil || row.Id != id {
		return nil, 0, exitcode.Newf(exitcode.NotFound, "the App's grant list changed while it was being read; run the command again")
	}
	page := &grantUsesDTO{Items: []grantUseDTO{}}
	if up := row.Uses; up != nil {
		page.Total = up.Total
		for _, u := range up.Items {
			if u != nil {
				page.Items = append(page.Items, grantUseRowFrom(&u.GrantUseFields))
			}
		}
	}
	return page, row.UseCount, nil
}

// grantUsesAsHolder is the person-holder arm (cli#4349, cor:acl:140:05): the
// signed-in person reads the uses of a grant they hold through myGrants, which
// lists only. The same two steps as the manager arm, over the person's own list.
func grantUsesAsHolder(ctx context.Context, f *cmdutil.Factory, id string, limit, offset int) (*grantUsesDTO, int, error) {
	client, err := f.GraphQLClient()
	if err != nil {
		return nil, 0, err
	}
	pos, err := findMyGrantPosition(ctx, client, id)
	if err != nil {
		return nil, 0, err
	}
	resp, err := gen.MyGrantUses(ctx, client, pos, limit, offset)
	if err != nil {
		return nil, 0, api.MapError(err)
	}
	var row *gen.MyGrantUsesMyGrantsGrantsPageItemsGrant
	if resp != nil && resp.MyGrants != nil && len(resp.MyGrants.Items) > 0 {
		row = resp.MyGrants.Items[0]
	}
	if row == nil || row.Id != id {
		return nil, 0, exitcode.Newf(exitcode.NotFound, "your grant list changed while it was being read; run the command again")
	}
	page := &grantUsesDTO{Items: []grantUseDTO{}}
	if up := row.Uses; up != nil {
		page.Total = up.Total
		for _, u := range up.Items {
			if u != nil {
				page.Items = append(page.Items, grantUseRowFrom(&u.GrantUseFields))
			}
		}
	}
	return page, row.UseCount, nil
}

// findMyGrantPosition pages the person's own grants, ids only, until id matches.
func findMyGrantPosition(ctx context.Context, client graphql.Client, id string) (int, error) {
	for off := 0; ; {
		resp, err := gen.MyGrantIds(ctx, client, grantUsesScanPage, off)
		if err != nil {
			return 0, api.MapError(err)
		}
		if resp == nil || resp.MyGrants == nil {
			return 0, exitcode.Newf(exitcode.Error, "server returned no personal grants page")
		}
		for i, g := range resp.MyGrants.Items {
			if g != nil && g.Id == id {
				return off + i, nil
			}
		}
		off += len(resp.MyGrants.Items)
		if len(resp.MyGrants.Items) == 0 || off >= resp.MyGrants.Total {
			return 0, exitcode.Newf(exitcode.NotFound, "grant not found among the grants you hold (the id given is not shown); an App key, run or impersonated credential sees none")
		}
	}
}

// findAppGrantPosition pages the App's grants, selecting ids only, until id
// matches, and returns its offset in that list.
func findAppGrantPosition(ctx context.Context, client graphql.Client, appRef, id string) (int, error) {
	for off := 0; ; {
		resp, err := gen.TeamAppGrantIds(ctx, client, appRef, grantUsesScanPage, off)
		if err != nil {
			return 0, api.MapError(err)
		}
		if resp == nil || resp.AppGrants == nil {
			return 0, exitcode.Newf(exitcode.Error, "server returned no grants page")
		}
		for i, g := range resp.AppGrants.Items {
			if g != nil && g.Id == id {
				return off + i, nil
			}
		}
		off += len(resp.AppGrants.Items)
		if len(resp.AppGrants.Items) == 0 || off >= resp.AppGrants.Total {
			return 0, exitcode.Newf(exitcode.NotFound, "grant not found among this App's grants, or you may not read them (the id given is not shown)")
		}
	}
}

func writeGrantUses(w io.Writer, page *grantUsesDTO, useCount int, manager bool, limit, offset int) error {
	if limit > 0 {
		if len(page.Items) == 0 {
			if page.Total > 0 {
				if offset < page.Total {
					return exitcode.Newf(exitcode.Error, "the server counted %d uses but returned none on this page (offset %d)", page.Total, offset)
				}
				if _, e := fmt.Fprintf(w, "No uses on this page: offset %d is past the end of %d uses.\n", offset, page.Total); e != nil {
					return e
				}
			} else if _, e := fmt.Fprintln(w, "No uses to show. You may not be allowed to read this grant's uses, or it has none: the server answers the same empty page either way."); e != nil {
				return e
			}
		} else {
			heads := []string{"ID", "AT", "NOTE", "RUN", "SESSION", "WORKER"}
			table := output.NewTable(w, heads...)
			for _, u := range page.Items {
				table.Row(output.SafeCell(u.ID), output.SafeCell(u.At), u.noteText(manager), output.SafeCell(dashIfNil(u.RunID)), output.SafeCell(dashIfNil(u.SessionID)), output.SafeCell(dashIfNil(u.WorkerID)))
			}
			if e := table.Flush(); e != nil {
				return e
			}
		}
	}
	_, e := fmt.Fprintf(w, "total: %d; returned: %d; offset: %d; limit: %d (--limit and --offset page the uses, not the grants; the server returns at most %d)\nuseCount: %d (as the server sent it)\n",
		page.Total, len(page.Items), offset, limit, grantUsesPageMax, useCount)
	return e
}
