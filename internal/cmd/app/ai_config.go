package app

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

// cli#4006 (hadron-server#1734, cor:dmo:050:12): `app ai-config clear`. A
// platform admin may clear a person's App's configs without being able to read
// that App, so nothing is read before or after the one mutation.

// appAIConfigClearedDTO is the --json shape of `app ai-config clear`.
type appAIConfigClearedDTO struct {
	App     string `json:"app"`
	Cleared bool   `json:"cleared"`
}

// newCmdAIConfig is the `app ai-config` group. It is NOT the top-level
// `ai-config` group, which edits AI service configuration rows by id.
func newCmdAIConfig(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ai-config <command>",
		Short: "Manage an App's own AI provider configuration",
		Long: `Manage the AI provider configuration stored on one App. This is not the
top-level "hadron ai-config" group, which edits AI service configuration rows by id,
and not "hadron app chatbot-ai-config", which selects the config the App's chats use.`,
	}
	cmd.AddCommand(newCmdAIConfigClear(f))
	return cmd
}

func newCmdAIConfigClear(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "clear <app-ref>",
		Short: "Clear an App's AI provider configuration",
		Long: `Clear the AI provider configuration stored on an App, in one server call. It
cannot be undone. For a user-owned App the server removes every named
configuration, disabled ones included; for an organization's App it removes only
the one named "default" (remove the others with "hadron ai-config rm <id>"). If
the App's chatbot AI config selection named a removed config, it becomes unset.
This is not "hadron app chatbot-ai-config clear", which removes only that
selection and no config.

The App's owning user, an ADMIN of the owning organization and a platform admin
may run it, a platform admin on a user-owned App included. The server decides,
and a refusal is reported as it came.

Pass an App ID or hrn:app:<root>:<slug>; it is sent as typed. No App, key or
config is read. Prints "✓ cleared the AI configuration of <app-ref>"; --json is
{app, cleared}. It succeeds when there was nothing to clear, so re-running after
a lost answer is safe. Without a terminal you must pass --yes.`,
		Example: `  hadron app ai-config clear hrn:app:acme.com:support --yes`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := args[0]
			if strings.TrimSpace(ref) == "" {
				return exitcode.Newf(exitcode.Usage, "an App reference is required; pass an App ID or hrn:app:<root>:<slug>")
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			if err := cmdutil.ConfirmDeletion(f.IOStreams, yes, "the AI configuration of App "+output.SafeCell(ref)); err != nil {
				return err
			}
			resp, err := gen.ClearAppAIConfig(cmd.Context(), client, ref)
			if err != nil {
				return api.MapErrorKeepingCode(err)
			}
			dto := appAIConfigClearedDTO{App: ref, Cleared: resp.ClearAppAIConfig}
			if err := output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if !dto.Cleared {
					return nil
				}
				_, err := fmt.Fprintf(w, "✓ cleared the AI configuration of %s\n", output.SafeCell(ref))
				return err
			}); err != nil {
				return err
			}
			if !dto.Cleared {
				return exitcode.Newf(exitcode.Error, "the server did not confirm that the AI configuration was cleared")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	return cmd
}
