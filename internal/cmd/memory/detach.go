package memory

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// detachDTO is the stable --json shape: the refs as sent and the server's answer.
// Exactly one of App and Handle is set; the other is null.
type detachDTO struct {
	Memory   string  `json:"memory"`
	App      *string `json:"app"`
	Handle   *string `json:"handle"`
	Detached bool    `json:"detached"`
}

func newCmdDetach(f *cmdutil.Factory) *cobra.Command {
	var app, handle string
	var yes bool
	cmd := &cobra.Command{
		Use:   "detach <memoryRef> (--app <app-id-or-urn> | --handle <handle>)",
		Short: "Detach a memory from an App",
		Long: `Detach a memory from an App: remove the attachment that memory attach made.
The memory itself is unchanged: it keeps its name, URN, class, owner and
content, and any attachment to another App stays.

If the memory isn't attached to that App, the command still succeeds only for
the memory's owner and, for an organization's knowledge, group and app
memories, its administrators and owners. Anyone else is refused, so detaching
your own attachment twice fails the second time. That includes whoever manages
the App: managing an App gives a say only over an attachment of that memory to
that App, so with no attachment its manager is refused too. The refusal is FORBIDDEN if
you can read the memory and MEMORY_NOT_FOUND if you can't.

Name the App with --app, or one of its rows in memory attachments with
--handle: exactly one of the two. --handle also detaches an App you may not
see. Detaching by handle removes every attachment of the memory to that App
(only your own, if all you did was attach it).

The server decides who may detach: whoever attached it (even after they can
no longer read the memory), the memory's owner, whoever manages the App, and
an administrator or owner of the memory's organization, for knowledge, group
and app memories only, never a personal or private memory. Anyone else is
refused, and the CLI prints the server's code and message as it answers; a
memory you cannot read is reported as not found. Only a person can detach, not
an App key, a run or a worker session.

It asks before it detaches on a terminal, and needs --yes otherwise. To undo
it, attach it again with memory attach. Memory and App references accept an
ID or a URN, with or without the hrn: prefix.`,
		Example: `  amalit memory detach hrn:mem:acme.com:handbook --app hrn:app:acme.com:coach
  amalit memory detach hrn:mem:acme.com:handbook --app acme.com:coach --yes --json
  amalit memory detach hrn:mem:acme.com:handbook --handle <handle>`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			byHandle := cmd.Flags().Changed("handle")
			if cmd.Flags().Changed("app") == byHandle {
				return exitcode.Newf(exitcode.Usage, "memory detach requires exactly one of --app and --handle")
			}
			memoryRef := cmdutil.CanonicalMemoryRef(args[0])
			dto := detachDTO{Memory: memoryRef, Detached: true}
			// target is how the prompt and the receipt name what is detached. A
			// handle cannot name its App: the CLI has not read the row.
			var target, prompt string
			if byHandle {
				if handle == "" {
					return exitcode.Newf(exitcode.Usage, "--handle is empty; copy one from memory attachments")
				}
				dto.Handle = &handle
				target = "the App behind handle " + wholeCell(handle)
				prompt = "Detach " + output.SafeCell(memoryRef) + " from " + target + "? This removes every attachment of " +
					output.SafeCell(memoryRef) + " to that App (only your own, if all you did was attach it)."
			} else {
				if app == "" {
					return exitcode.Newf(exitcode.Usage, "--app is empty; give an App ID or URN, or use --handle")
				}
				appRef, err := cmdutil.CanonicalAppRef("--app", app)
				if err != nil {
					return err
				}
				dto.App = &appRef
				target = output.SafeCell(appRef)
				prompt = "Detach " + output.SafeCell(memoryRef) + " from " + target + "?"
			}
			if err := cmdutil.Confirm(f.IOStreams, yes, prompt); err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			// One mutation, no client-side authority check (cor:api:240:01): the
			// server answers with the refusal table's code and message.
			var detached bool
			if byHandle {
				resp, err := gen.DetachMemoryFromAppByHandle(cmd.Context(), client, memoryRef, handle)
				if err != nil {
					return api.MapErrorKeepingCode(err)
				}
				detached = resp != nil && resp.DetachMemoryFromApp
			} else {
				resp, err := gen.DetachMemoryFromApp(cmd.Context(), client, memoryRef, *dto.App)
				if err != nil {
					return api.MapErrorKeepingCode(err)
				}
				detached = resp != nil && resp.DetachMemoryFromApp
			}
			if !detached {
				return exitcode.Newf(exitcode.Error, "the server did not confirm the detach; nothing is claimed")
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if _, err := fmt.Fprintf(w, "✓ detached %s from %s\n", output.SafeCell(memoryRef), target); err != nil {
					return err
				}
				if !byHandle {
					return nil
				}
				// One handle can cover several rows: what is left is the server's to say.
				_, err := fmt.Fprintf(w, "See what remains: amalit memory attachments %s\n", wholeCell(memoryRef))
				return err
			})
		},
	}
	cmd.Flags().StringVar(&app, "app", "", "App ID or URN (this or --handle)")
	cmd.Flags().StringVar(&handle, "handle", "", "attachment handle from memory attachments (this or --app)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip the confirmation prompt")
	return cmd
}
