package team

import (
	"fmt"
	"io"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/spf13/cobra"
)

// cli#4288: `team grant blank-use-note <event-id>` (blankGrantUseNote,
// hadron-server#7536, cor:acl:140:03 "The Note On A Recorded Use"). Whoever
// manages the App blanks the note of one recorded use. The CLI adds no rule of
// its own: no local gate on the caller, and the server's answer is printed as
// it came. The use event and the grant's count stay; the blanking is recorded
// on the event (when, and by whom for the App's managers).

const blankNoteRotateWarning = "The note is blanked here, but blanking does not reach database backups already taken: if it held a secret, rotate the secret."

const blankUseNoteLong = `Blank the note of one recorded use of a grant. <event-id> is the id of the USE
event, the id of an entry in the grant's uses (GraphQL Grant.uses). This CLI has
no listing of them yet. It is not the grant id. The use stays listed, with no note and
the time it was blanked; the grant's use count is unchanged. Only whoever
manages the App may blank a note.

A note is never the place for a secret, so never put a secret in a note. If one
was there, blanking it here is not enough: blanking does not reach database
backups already taken, so rotate the secret.

A use already blanked is a success: the server answers with the grant
unchanged and the first blanking stands, so the time printed is the first one.
This command prints the returned grant and does not say it blanked anything.

--json is the grant as the server answers it (as its manager reads it), with
uses: {total, items[]}, newest first, one page of at most 200; each use has id,
at, detail (null once blanked), detailBlankedAt, detailBlankedByUserId, runId,
sessionId and workerId. The warning above goes to stderr under --json. The
text form prints the grant, the use you named and the count of the others.

Only a person acting as themselves may call it: a worker session, a run, an App
key or an impersonated session is refused by the server, and so is a platform
admin whose only claim is the platform role on a person's App. The CLI checks
none of this. Run it outside a bound worker worktree: from one the CLI sends the
worker session, so the call is always refused there, as for the other
person-only writes.

Refusals: GRANT_NOT_MANAGER exits 8. It is one answer for a caller who may not
blank and for an unknown event, another App's event or an event that is not a
use, and this command does not say which. GRANT_USE_HAS_NO_NOTE exits 21: the
use was recorded without a note, so there is nothing to blank (only a manager
reads it).`

const blankNoteUnconfirmedWarning = "Blanking does not reach database backups already taken: if the note held a secret, rotate the secret."

type grantUseDTO struct {
	ID                    string  `json:"id"`
	At                    string  `json:"at"`
	Detail                *string `json:"detail"`
	DetailBlankedAt       *string `json:"detailBlankedAt"`
	DetailBlankedByUserID *string `json:"detailBlankedByUserId"`
	RunID                 *string `json:"runId"`
	SessionID             *string `json:"sessionId"`
	WorkerID              *string `json:"workerId"`
}

type grantUsesDTO struct {
	Total int           `json:"total"`
	Items []grantUseDTO `json:"items"`
}

// blankedGrantDTO is the grant as its manager reads it, plus the uses the
// server listed with it.
type blankedGrantDTO struct {
	managerGrantDTO
	Uses grantUsesDTO `json:"uses"`
}

func blankedGrantFrom(g *gen.TeamBlankGrantUseNoteBlankGrantUseNoteGrant) blankedGrantDTO {
	dto := blankedGrantDTO{managerGrantDTO: managerGrantFrom(&g.GrantManagerFields), Uses: grantUsesDTO{Items: []grantUseDTO{}}}
	if g.Uses == nil {
		return dto
	}
	dto.Uses.Total = g.Uses.Total
	for _, u := range g.Uses.Items {
		if u == nil {
			continue
		}
		dto.Uses.Items = append(dto.Uses.Items, grantUseDTO{ID: u.Id, At: u.At, Detail: u.Detail, DetailBlankedAt: u.DetailBlankedAt,
			DetailBlankedByUserID: u.DetailBlankedByUserId, RunID: u.RunId, SessionID: u.SessionId, WorkerID: u.WorkerId})
	}
	return dto
}

func newCmdTeamGrantBlankUseNote(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "blank-use-note <event-id>",
		Short:   "Blank the note of one recorded use of a grant",
		Long:    blankUseNoteLong,
		Example: "  amalit team grant blank-use-note <use-event-id>\n  amalit team grant blank-use-note <use-event-id> --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := requiredID("the use event id", args[0])
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.TeamBlankGrantUseNote(cmd.Context(), client, id)
			if err != nil {
				return api.MapError(err)
			}
			if resp == nil || resp.BlankGrantUseNote == nil {
				return exitcode.Newf(exitcode.Error, "server returned no grant result")
			}
			dto := blankedGrantFrom(resp.BlankGrantUseNote)
			// Decide once, before anything is written, so text and --json agree.
			use, err := namedUse(dto, id)
			if err != nil {
				return err
			}
			if f.JSON {
				warn := blankNoteRotateWarning
				if use == nil {
					warn = blankNoteUnconfirmedWarning
				}
				_, _ = fmt.Fprintln(f.IOStreams.ErrOut, warn)
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				return writeBlankedUse(w, dto, id, use)
			})
		},
	}
}

// namedUse finds the use the caller named in the page the server listed. nil
// with no error means the use is not in the page; an error means the server
// answered but the use still shows no blanking, which nothing here may report
// as one.
func namedUse(dto blankedGrantDTO, eventID string) (*grantUseDTO, error) {
	for i := range dto.Uses.Items {
		u := &dto.Uses.Items[i]
		if u.ID != eventID {
			continue
		}
		if u.DetailBlankedAt == nil {
			return nil, exitcode.Newf(exitcode.Error, "the server answered, but use %s shows no blanked time (note: %s); nothing here confirms it was blanked", output.SafeCell(u.ID), noteState(u.Detail))
		}
		return u, nil
	}
	return nil, nil
}

func writeBlankedUse(w io.Writer, dto blankedGrantDTO, eventID string, use *grantUseDTO) error {
	if err := writeGrantFields(w, managerGrantNames, dto.cells(), managerGrantValuesAt, dto.Action); err != nil {
		return err
	}
	listed := len(dto.Uses.Items)
	if use == nil {
		// The server answered, but the use is not in the page it listed: say so,
		// never guess a time or claim a blanking this output cannot show.
		fmt.Fprintf(w, "use %s: not among the uses listed, so its state is not shown (%d of %d listed)\n", output.SafeCell(eventID), listed, dto.Uses.Total)
		_, err := fmt.Fprintln(w, blankNoteUnconfirmedWarning)
		return err
	}
	fmt.Fprintf(w, "use %s: at %s, note blanked at %s by %s\n", output.SafeCell(use.ID), output.SafeCell(use.At), output.SafeCell(*use.DetailBlankedAt), blankedByText(use.DetailBlankedByUserID))
	fmt.Fprintf(w, "uses listed: %d of %d (the one named included)\n", listed, dto.Uses.Total)
	_, err := fmt.Fprintln(w, blankNoteRotateWarning)
	return err
}

func noteState(detail *string) string {
	if detail == nil {
		return "no note was recorded"
	}
	return "its note is still present"
}

func blankedByText(id *string) string {
	if id == nil {
		return "—"
	}
	return output.SafeCell(*id)
}
