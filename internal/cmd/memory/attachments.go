package memory

import (
	"fmt"
	"io"
	"math"

	"github.com/spf13/cobra"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// attachmentsDTO is the stable --json shape of memory attachments. A withheld
// list has withheld true with total and items null: never an empty list.
type attachmentsDTO struct {
	Memory   string          `json:"memory"`
	Withheld bool            `json:"withheld"`
	Total    *int            `json:"total"`
	Limit    int             `json:"limit"`
	Offset   int             `json:"offset"`
	Items    []attachmentDTO `json:"items"`
}

// attachmentDTO is one row. A null App is an App the viewer may not see.
type attachmentDTO struct {
	Handle           string            `json:"handle"`
	App              *attachmentAppDTO `json:"app"`
	AttachedByID     *string           `json:"attachedById"`
	AttachedByHandle *string           `json:"attachedByHandle"`
	CreatedAt        string            `json:"createdAt"`
	Active           bool              `json:"active"`
}

type attachmentAppDTO struct {
	ID   string `json:"id"`
	URN  string `json:"urn"`
	Name string `json:"name"`
}

const unseenApp = "an App in another organization"

// attachmentsPageCap is the server's largest appLinksPage page.
const attachmentsPageCap = 200

// wholeCell is SafeCell without its length bound: a handle is opaque and is
// pasted back, so it is shown whole.
func wholeCell(s string) string { return output.SafeLine(s, len(s)) }

func newCmdAttachments(f *cmdutil.Factory) *cobra.Command {
	var limit, offset int
	cmd := &cobra.Command{
		Use:   "attachments <memoryRef>",
		Short: "List the Apps a memory is attached to",
		Long: `List a memory's attachments: the Apps it is attached to, one row per
attachment, so you can find what to detach.

The list is for the memory's owner and, for an organization's knowledge, group
and app memories, its administrators and owners. Anyone else who can read the
memory is told the list is not shown to them, which is not the same as having
no attachments. Only a person gets it, not an App key, a run or a worker
session; the command always asks as the signed-in person.

An App you may not see reads "an App in another organization" (also when it
belongs to a person) and shows no attacher; it can still be detached. An
inactive attachment does not count right now and is marked inactive. The list
leaves out attachments to Apps that are uninstalled or deleted, or whose
organization or owner is deleted.

Each row has an opaque handle for memory detach --handle. Rows of one App share
it, so detaching by it removes all of that App's rows. Copy it from a fresh
list: a handle can stop working.

--limit takes the page size (default 20; the server caps a page at 200; 0 gives
the total alone) and --offset the first row. With --json: {memory, withheld,
total, limit, offset, items}; limit is the page size after that cap, a withheld
list has total and items null, and an App you may not see is "app": null.`,
		Example: `  hadron memory attachments hrn:mem:acme.com:handbook
  hadron memory attachments hrn:mem:acme.com:handbook --limit 50 --offset 50 --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 0 || int64(limit) > math.MaxInt32 || offset < 0 || int64(offset) > math.MaxInt32 {
				return exitcode.Newf(exitcode.Usage, "--limit and --offset take 0..2147483647; the server caps a page at 200 rows")
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			memoryRef := cmdutil.CanonicalMemoryRef(args[0])
			// The plain context: a person's read, never the worktree's session,
			// which the server refuses.
			resp, err := gen.MemoryAttachments(cmd.Context(), client, memoryRef, limit, offset)
			if err != nil {
				return api.MapErrorKeepingCode(err)
			}
			if resp == nil || resp.Memory == nil {
				return exitcode.Newf(exitcode.NotFound, "memory not found")
			}
			dto := attachmentsDTO{Memory: memoryRef, Limit: min(limit, attachmentsPageCap), Offset: offset, Withheld: true}
			if page := resp.Memory.AppLinksPage; page != nil {
				dto.Withheld, dto.Total, dto.Items = false, &page.Total, []attachmentDTO{}
				for _, r := range page.Items {
					if r == nil {
						return exitcode.Newf(exitcode.Error, "server returned an incomplete attachment list")
					}
					row := attachmentDTO{
						Handle: r.LinkHandle, AttachedByID: r.AttachedById, AttachedByHandle: r.AttachedByHandle,
						CreatedAt: r.CreatedAt, Active: r.Active,
					}
					if r.App != nil {
						row.App = &attachmentAppDTO{ID: r.App.Id, URN: r.App.Urn, Name: r.App.Name}
					}
					dto.Items = append(dto.Items, row)
				}
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				return writeAttachments(w, dto, cmd.Flags().Changed("limit"))
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "page size (the server caps it at 200); 0 gives the total alone")
	cmd.Flags().IntVar(&offset, "offset", 0, "first row of the page")
	return cmd
}

// writeAttachments prints the table. limitSet keeps a user's --limit in the
// next-page hint.
func writeAttachments(w io.Writer, dto attachmentsDTO, limitSet bool) error {
	if dto.Withheld {
		_, err := fmt.Fprintf(w, "The attachments of %s are not shown to you: the list is for its owner and, for an organization's knowledge, group and app memories, its administrators and owners.\n",
			output.SafeCell(dto.Memory))
		return err
	}
	if len(dto.Items) > 0 {
		t := output.NewTable(w, "HANDLE", "APP", "ATTACHED BY", "ATTACHED", "STATE")
		for _, r := range dto.Items {
			app, by, state := unseenApp, output.Dash(r.AttachedByHandle), "inactive"
			if r.App != nil {
				app = output.SafeCell(r.App.URN)
				if r.AttachedByHandle == nil || *r.AttachedByHandle == "" {
					by = output.Dash(r.AttachedByID)
				}
			}
			if r.Active {
				state = "active"
			}
			t.Row(wholeCell(r.Handle), app, output.SafeCell(by), output.SafeCell(r.CreatedAt), state)
		}
		if err := t.Flush(); err != nil {
			return err
		}
	}
	if next := dto.Offset + len(dto.Items); len(dto.Items) > 0 && next < *dto.Total {
		more := fmt.Sprintf("More rows: --offset %d", next)
		if limitSet {
			more += fmt.Sprintf(" --limit %d", dto.Limit)
		}
		if _, err := fmt.Fprintln(w, more); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "total: %d; on this page: %d. Attachments to uninstalled or deleted Apps are not listed.\n", *dto.Total, len(dto.Items))
	return err
}
