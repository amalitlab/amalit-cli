package app

// `hadron app pii deleted` (cli#4082, server#6837): the caller's deleted Apps
// that still have a personal-data access record, so `pii record <appId>` has an
// ID to take. The session rule is pii.go's: the list is a person's own, so a
// bound worktree sends its session and the server refuses.

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

type piiDeletedAppDTO struct {
	AppID string `json:"appId"`
	// Name is the App's name when it was deleted.
	Name      string `json:"name"`
	DeletedAt string `json:"deletedAt"`
}

type piiDeletedPageDTO struct {
	Items     []piiDeletedAppDTO `json:"items"`
	HasMore   bool               `json:"hasMore"`
	EndCursor *string            `json:"endCursor"`
}

func newCmdPiiDeleted(f *cmdutil.Factory) *cobra.Command {
	var limit int
	var after string
	cmd := &cobra.Command{
		Use:   "deleted",
		Short: "List deleted Apps that still have a personal-data access record",
		Long: `List your deleted Apps that still have an access record, the latest deletion
first: 20 by default, at most 200 (--limit). Each line gives the App ID, the
name it had when it was deleted, and the deletion time. Read a record with
` + "`hadron app pii record <appId>`" + `.

The list holds deleted Apps of the organizations you are an ADMIN or OWNER of
now, and those you owned yourself. Anyone else gets an empty page. An App leaves
the list when the last row of its record is deleted, 13 months after it was
written. An uninstalled App is not in it: the list is of deleted Apps only.

--json is {"items": [{"appId", "name", "deletedAt"}], "hasMore", "endCursor"}.
When hasMore is true, pass endCursor as --after for the next page.

The list is for a person acting as themselves. It is refused from a worker
session (and so from a bound worktree, as APP_NOT_FOUND); run it outside a
worker's worktree.`,
		Example: `  hadron app pii deleted
  hadron app pii deleted --limit 100 --json
  hadron app pii deleted --after <endCursor>`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("limit") && (limit < 1 || limit > piiPageMax) {
				return exitcode.Newf(exitcode.Usage, "--limit must be from 1 to %d", piiPageMax)
			}
			if cmd.Flags().Changed("after") && strings.TrimSpace(after) == "" {
				return exitcode.Newf(exitcode.Usage, "--after was given a blank value; pass the endCursor of the previous page")
			}
			guard, err := piiContext(cmd.Context(), f)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			ctx, err := guard(cmd.Context())
			if err != nil {
				return err
			}
			var afterArg *string
			if cmd.Flags().Changed("after") {
				afterArg = &after
			}
			var limitArg *int
			if cmd.Flags().Changed("limit") {
				limitArg = &limit
			}
			resp, err := gen.DeletedAppsWithPiiAccessRecord(ctx, client, afterArg, limitArg)
			if err != nil {
				return piiDeletedError(err, api.SessionIn(ctx) != "")
			}
			got := resp.DeletedAppsWithPiiAccessRecord
			if got == nil {
				return piiNoReply()
			}
			page := piiDeletedPageDTO{Items: []piiDeletedAppDTO{}, HasMore: got.HasMore, EndCursor: got.EndCursor}
			for _, it := range got.Items {
				if it != nil {
					page.Items = append(page.Items, piiDeletedAppDTO{AppID: it.AppId, Name: it.Name, DeletedAt: it.DeletedAt})
				}
			}
			switch {
			case page.HasMore && page.EndCursor != nil:
				_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "More Apps follow: hadron app pii deleted --after %s\n", piiQuote(*page.EndCursor))
			case page.HasMore:
				_, _ = fmt.Fprintln(f.IOStreams.ErrOut, "More Apps follow, but the server gave no cursor to continue from: this list is incomplete.")
			}
			return output.Write(f.IOStreams, f.JSON, page, func(w io.Writer) error { return writePiiDeleted(w, page, cmd.Flags().Changed("after")) })
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 0, "Apps per page, 1 to 200 (omitted: the server's default, 20)")
	cmd.Flags().StringVar(&after, "after", "", "continue from the endCursor of the previous page (omitted: the latest deletions)")
	return cmd
}

// piiDeletedError: this command names no App, so the server's bare "App not
// found." to a worker session would mislead; say whose list it is.
func piiDeletedError(err error, sessionSent bool) error {
	const field = "deletedAppsWithPiiAccessRecord"
	if api.IsUnknownQueryField(err, field) {
		return exitcode.Newf(exitcode.Error, "this hadron-server is too old to list deleted Apps with an access record (no %s field; needs hadron-server #6837) — upgrade the server (server said: %s)", field, output.SafeCell(api.ServerMessage(err)))
	}
	mapped := api.MapErrorKeepingCode(err)
	if !api.HasErrorCode(err, "APP_NOT_FOUND") {
		return mapped
	}
	// Without a session the refused caller is an App key, a run or an
	// impersonated session.
	why := "The list is only for a person acting as themselves."
	if sessionSent {
		why = "This is the server's answer to a worker session. The list is for a person acting as themselves: run this outside the worker's worktree."
	}
	return api.WithServerCode(exitcode.Newf(exitcode.FromError(mapped), "%s\n%s", mapped.Error(), why), err)
}

// writePiiDeleted: later says this page followed a cursor, so an empty one is the
// end of the list and not an empty list.
func writePiiDeleted(w io.Writer, page piiDeletedPageDTO, later bool) error {
	if len(page.Items) == 0 {
		if page.HasMore {
			_, _ = fmt.Fprintln(w, "no Apps on this page")
		} else if later {
			_, _ = fmt.Fprintln(w, "no more deleted Apps whose record you may read")
		} else {
			_, _ = fmt.Fprintln(w, "no deleted App whose record you may read")
		}
		return nil
	}
	table := output.NewTable(w, "APP ID", "DELETED", "NAME")
	for _, a := range page.Items {
		table.Row(output.SafeCell(a.AppID), output.SafeCell(a.DeletedAt), output.SafeCell(a.Name))
	}
	return table.Flush()
}
