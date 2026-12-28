package team

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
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
		Long: `Give a worker another name, to correct a badly chosen one. The name
changes, and so does the worker's URN: it is reissued from the new name and
the old URN text stops resolving. The id never changes, so name the worker by
id wherever a reference must survive a rename. Chat
messages and work records already written keep the old name. The old name is
free for another worker to cast or rename to; until one does, a lookup or a
mention of it still reaches this worker, and this worker can take it back. A
worker with no name gets its first one here.

Before anything is written it prints to stderr how many sessions, chat messages
and work records the worker has (also with --yes and --json). The numbers never
refuse a rename; if they cannot be read, nothing is renamed. On a terminal it
then asks; without one, --yes is required (exit 2 otherwise).

The server applies the cast's name rules: a name another live worker has, or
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
		Example: `  amalit team worker rename Iris Irene --app acme.com:eng-team
  amalit team worker rename Iris Irene --app acme.com:eng-team --yes --json`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var claim *gen.ActInstructionInput
			if cmd.Flags().Changed("instruction") {
				c, err := parseInstruction(instructionRaw)
				if err != nil {
					return err
				}
				claim = c
			}
			// Before the first lookup: a rebind during it, or while the prompt
			// waits, is refused.
			snap := snapshotForInstruction(cmd.Context())
			w, err := workerForArg(cmd, f, args[0])
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}

			// route is the session the rename goes out through ("" from an
			// unbound shell). It is checked before the counts are read, so a
			// binding that can't carry the rename refuses first, and again
			// after the prompt.
			route := func() (string, error) {
				session, why, err := instructedSession(cmd.Context(), f, snap, w.AppId)
				if err == nil && why != "" {
					err = exitcode.Newf(exitcode.Usage, "this worktree has a session binding, but %s, so the rename can't go out through it; nothing was written. Run it from an unbound shell as yourself, or in a worktree bound to a worker of the target's App", why)
				}
				return session, err
			}

			if _, err := route(); err != nil {
				return err
			}
			// A lookup like the others: it carries no session.
			counts, err := readHistoryCounts(cmd.Context(), f, w.Id)
			if err != nil {
				return err
			}
			newName := args[1]
			// cli#4592 item 4: a nameless worker's displayName is its URN
			// (amalit-server#8876), which is no old name; the server says it
			// "gets its first name here", and so does this.
			nameless := workerIsNameless(w.DisplayName, w.Urn)
			if nameless {
				fmt.Fprintf(f.IOStreams.ErrOut, "Worker %s has no name yet and this history:\n  sessions: %d\n  chat messages: %d\n  work records: %d\n",
					w.Id, counts.Sessions, counts.ChatMessages, counts.WorkRecords)
			} else {
				fmt.Fprintf(f.IOStreams.ErrOut, "Worker %s has this history, which keeps the old name:\n  sessions: %d\n  chat messages: %d\n  work records: %d\n",
					w.DisplayName, counts.Sessions, counts.ChatMessages, counts.WorkRecords)
			}
			question := fmt.Sprintf("Rename worker %s (%s) to %q?", w.DisplayName, w.Id, newName)
			if nameless {
				question = fmt.Sprintf("Give worker %s its first name, %q?", w.Id, newName)
			}
			if err := cmdutil.Confirm(f.IOStreams, yes, question); err != nil {
				return err
			}

			session, err := route()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if session != "" {
				noteEndedBinding(ctx, snap.b)
				ctx = api.WithSession(ctx, session)
			}
			var renamed *gen.WorkerFields
			if claim == nil {
				resp, err := gen.RenameWorker(ctx, client, w.Id, newName)
				if err != nil {
					return renameRefusal(err, w.Id, session)
				}
				if resp.RenameWorker != nil {
					renamed = &resp.RenameWorker.WorkerFields
				}
			} else {
				resp, err := gen.RenameWorkerInstructed(ctx, client, w.Id, newName, claim)
				if err != nil {
					return renameRefusal(err, w.Id, session)
				}
				if resp.RenameWorker != nil {
					renamed = &resp.RenameWorker.WorkerFields
				}
			}
			if renamed == nil || renamed.Id != w.Id {
				return exitcode.Newf(exitcode.Error, "the server did not return the renamed worker; outcome unknown, inspect the worker (`amalit team worker get %s`) before retrying", w.Id)
			}

			dto := workerRenameDTO{workerDTO: workerDTOFromFields(*renamed), PreviousName: w.DisplayName, HistoryCounts: counts, Status: "renamed"}
			if renamed.DisplayName == w.DisplayName {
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
				if nameless {
					_, err := fmt.Fprintf(out, "✓ gave worker %s its first name, %s\n  slug: %s%s\n  urn:  %s\n",
						dto.ID, dto.Name, dto.Slug, unchangedMark(dto.Slug == w.Slug), urn)
					return err
				}
				_, err := fmt.Fprintf(out, "✓ renamed worker %s to %s (%s)\n  slug: %s%s\n  urn:  %s\nChat messages and work records already written keep the old name. %q is free for another worker; until one takes it, a lookup of it still reaches this worker.\n",
					w.DisplayName, dto.Name, dto.ID, dto.Slug, unchangedMark(dto.Slug == w.Slug), urn, w.DisplayName)
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt (the counts are still printed)")
	cmd.Flags().StringVar(&instructionRaw, "instruction", "", instructionFlagUsage)
	return cmd
}

// workerIsNameless reports a worker with no name: the server answers its
// displayName with its URN (amalit-server#8876), so the two are equal. A URN is
// a label here, never a name and never an identifier (cli#4592).
func workerIsNameless(displayName string, urn *string) bool {
	return urn != nil && *urn != "" && displayName == *urn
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
		// The mapped error stays on the chain: the --json envelope reads an
		// internal fault's requestId from it (cli#4053).
		return historyCountsDTO{}, api.WithServerCode(api.WithCause(exitcode.Newf(exitcode.FromError(mapped),
			"cannot read the worker's history counts, so nothing was renamed: %v", mapped), mapped), err)
	}
	c := resp.WorkerHistoryCounts
	if c == nil || c.WorkerId != workerID {
		return historyCountsDTO{}, exitcode.Newf(exitcode.Error, "the server returned no history counts for this worker, so nothing was renamed")
	}
	return historyCountsDTO{Sessions: c.Sessions, ChatMessages: c.ChatMessages, WorkRecords: c.WorkRecords}, nil
}

// renameRefusal is the server's refusal whole, with its code named in the text
// (--json also carries it as serverCode). An error that is not a refusal
// before the write (a lost, uncoded or internal answer) says the rename may
// have happened.
func renameRefusal(err error, workerID, session string) error {
	mapped := api.MapError(err)
	code := api.ServerCodeOf(err)
	text := mapped.Error()
	if code != "" {
		text = fmt.Sprintf("%s (%s)", text, code)
	}
	exit := exitcode.FromError(mapped)
	if session != "" && exit == exitcode.Forbidden {
		text += "\n" + boundSigningHint
	}
	if !api.IsRefusedBeforeCommit(err) {
		text += fmt.Sprintf("\nthe outcome is unknown: inspect the worker (`amalit team worker get %s`) before retrying", workerID)
	}
	// The mapped error, not the raw one, is the cause: the --json envelope
	// reads an internal fault's requestId from it (cli#4053).
	out := api.WithCause(exitcode.Newf(exit, "%s", text), mapped)
	if code == "" {
		return out
	}
	return api.WithServerCode(out, err)
}
