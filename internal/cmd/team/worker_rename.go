package team

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// cli#3920 (hadron-server#1077, cor:agt:020:02): rename a worker. A rename is
// always allowed, after the person has seen how much history keeps the old
// name, so the counts read is a precondition of the write: no counts, no
// rename.

// historyCountsDTO is the server's workerHistoryCounts, numbers only.
type historyCountsDTO struct {
	Sessions     int `json:"sessions"`
	ChatMessages int `json:"chatMessages"`
	WorkRecords  int `json:"workRecords"`
}

// workerRenameDTO is the stable --json shape of `worker rename`: workerDTO as
// the server returned it, plus the name before, the counts shown before the
// write, and status "renamed" or "unchanged".
type workerRenameDTO struct {
	workerDTO
	PreviousName  string           `json:"previousName"`
	HistoryCounts historyCountsDTO `json:"historyCounts"`
	Status        string           `json:"status"`
}

func newCmdWorkerRename(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	var instructionRaw string
	cmd := &cobra.Command{
		Use:   "rename <name-or-id> <new-name> [--instruction <kind>:<ref>] [--yes]",
		Short: "Rename a worker, after showing how much history keeps the old name",
		Long: `Give a worker another name, to correct a badly chosen one. Only the name
changes: the slug and the URN stay, so published links keep working. Chat
messages and work records already written keep the old name, and the old name
stays reserved for this worker forever: nobody else can take it, and this
worker can take it back.

Before anything is written it prints to stderr how many sessions, chat messages
and work records the worker has (also with --yes and --json). The numbers never
refuse a rename; if they cannot be read, nothing is renamed. On a terminal it
then asks; without one, --yes is required (exit 2 otherwise).

The server applies the cast's name rules: a name another worker has or had, or
one too close to it (exit 5), and a blank or reserved name (exit 2), each shown
with its code. A retired worker is refused (exit 5).

Who may rename: an App manager, as themselves, from a directory with no
binding. From a worktree bound to a worker the rename goes through that
worker's session, never as the person behind it: without --instruction it is
refused (exit 8); with --instruction it is admitted when the worker's holder
manages the App. A binding that is incomplete, for another server, or for an
App other than the worker's refuses before any write (exit 2).

` + instructionHelp + `

<name-or-id>: a NAME resolves within --app, the App context or the binding; an
id or worker URN needs no App.

--json is the worker (as ` + "`worker update`" + ` prints it) plus previousName,
historyCounts {sessions, chatMessages, workRecords} and status "renamed", or
"unchanged" when the worker already had that name.`,
		Example: `  hadron team worker rename Iris Irene --app acme.com:eng-team
  hadron team worker rename Iris Irene --app acme.com:eng-team --yes --json`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var claim *gen.ActInstructionInput
			var snap instructionSnapshot
			if cmd.Flags().Changed("instruction") {
				c, err := parseInstruction(instructionRaw)
				if err != nil {
					return err
				}
				claim = c
				// Before the first lookup: a rebind during it is refused.
				snap = snapshotForInstruction(cmd.Context())
			}
			w, err := workerForArg(cmd, f, args[0])
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}

			// route is who the rename is sent as. It is resolved before the
			// counts are read, so a binding that can't carry the edit refuses
			// first, and again after the prompt, so a rebind during it does too.
			route := func() (context.Context, string, error) {
				ctx := cmd.Context()
				var session string
				if claim == nil {
					s, err := signingSession(ctx, f)
					if err != nil {
						return nil, "", err
					}
					session = s
				} else {
					s, why, err := instructedSession(ctx, f, snap, w.AppId)
					if err != nil {
						return nil, "", err
					}
					if why != "" {
						return nil, "", instructionRefusal(snap, why)
					}
					session = s
				}
				if session != "" {
					ctx = api.WithSession(ctx, session)
				}
				return ctx, session, nil
			}

			if _, _, err := route(); err != nil {
				return err
			}
			// A lookup like the others: it carries no session.
			counts, err := readHistoryCounts(cmd.Context(), f, w.Id)
			if err != nil {
				return err
			}
			newName := args[1]
			fmt.Fprintf(f.IOStreams.ErrOut, "Worker %s has this history, which keeps the old name:\n  sessions: %d\n  chat messages: %d\n  work records: %d\n",
				w.Name, counts.Sessions, counts.ChatMessages, counts.WorkRecords)
			if err := cmdutil.Confirm(f.IOStreams, yes, fmt.Sprintf("Rename worker %s (%s) to %q?", w.Name, w.Id, newName)); err != nil {
				return err
			}

			ctx, session, err := route()
			if err != nil {
				return err
			}
			if claim != nil && session != "" {
				noteEndedBinding(ctx, snap.b)
			}
			var renamed *gen.WorkerFields
			if claim == nil {
				resp, err := gen.RenameWorker(ctx, client, w.Id, newName)
				if err != nil {
					return renameRefusal(err, session)
				}
				if resp.RenameWorker != nil {
					renamed = &resp.RenameWorker.WorkerFields
				}
			} else {
				resp, err := gen.RenameWorkerInstructed(ctx, client, w.Id, newName, claim)
				if err != nil {
					return renameRefusal(err, session)
				}
				if resp.RenameWorker != nil {
					renamed = &resp.RenameWorker.WorkerFields
				}
			}
			if renamed == nil || renamed.Id != w.Id {
				return exitcode.Newf(exitcode.Error, "the server did not return the renamed worker; outcome unknown, inspect the worker (`hadron team worker get %s`) before retrying", w.Id)
			}

			dto := workerRenameDTO{workerDTO: workerDTOFromFields(*renamed), PreviousName: w.Name, HistoryCounts: counts, Status: "renamed"}
			if renamed.Name == w.Name {
				dto.Status = "unchanged"
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(out io.Writer) error {
				if dto.Status == "unchanged" {
					_, err := fmt.Fprintf(out, "worker %s (%s) already has that name; nothing changed\n", dto.Name, dto.ID)
					return err
				}
				urn := "-"
				if dto.URN != nil {
					urn = *dto.URN + unchangedMark(w.Urn != nil && *w.Urn == *dto.URN)
				}
				_, err := fmt.Fprintf(out, "✓ renamed worker %s to %s (%s)\n  slug: %s%s\n  urn:  %s\nChat messages and work records already written keep the old name, and %q stays reserved for this worker.\n",
					w.Name, dto.Name, dto.ID, dto.Slug, unchangedMark(dto.Slug == w.Slug), urn, w.Name)
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt (the counts are still printed)")
	cmd.Flags().StringVar(&instructionRaw, "instruction", "", instructionFlagUsage)
	return cmd
}

func unchangedMark(same bool) string {
	if same {
		return " (unchanged)"
	}
	return ""
}

// readHistoryCounts is the precondition of a rename: any failure, including a
// server that predates the read, means nothing is renamed.
func readHistoryCounts(ctx context.Context, f *cmdutil.Factory, workerID string) (historyCountsDTO, error) {
	client, err := f.GraphQLClient()
	if err != nil {
		return historyCountsDTO{}, err
	}
	resp, err := gen.WorkerHistoryCounts(ctx, client, workerID)
	if err != nil {
		mapped := api.MapErrorKeepingCode(err)
		return historyCountsDTO{}, api.WithServerCode(exitcode.Newf(exitcode.FromError(mapped),
			"cannot read the worker's history counts, so nothing was renamed: %v", mapped), err)
	}
	c := resp.WorkerHistoryCounts
	if c == nil || c.WorkerId != workerID {
		return historyCountsDTO{}, exitcode.Newf(exitcode.Error, "the server returned no history counts for this worker, so nothing was renamed")
	}
	return historyCountsDTO{Sessions: c.Sessions, ChatMessages: c.ChatMessages, WorkRecords: c.WorkRecords}, nil
}

// renameRefusal is the server's refusal whole, with its code named in the text
// (--json also carries it as serverCode).
func renameRefusal(err error, session string) error {
	mapped := api.MapError(err)
	code := api.ServerCodeOf(err)
	if code == "" {
		return mapped
	}
	text := fmt.Sprintf("%s (%s)", mapped.Error(), code)
	if session != "" && exitcode.FromError(mapped) == exitcode.Forbidden {
		text += "\n" + boundSigningHint
	}
	return api.WithServerCode(exitcode.Newf(exitcode.FromError(mapped), "%s", text), err)
}
