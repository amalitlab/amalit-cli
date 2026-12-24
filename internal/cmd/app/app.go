// Package app implements `amalit app ...`.
package app

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

func NewCmdApp(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "app <command>",
		Aliases: []string{"apps"},
		Short:   "Work with Hadron Apps",
	}
	cmd.AddCommand(newCmdUse(f))
	cmd.AddCommand(newCmdLs(f))
	cmd.AddCommand(newCmdGet(f))
	cmd.AddCommand(newCmdAgent(f))
	cmd.AddCommand(newCmdMemories(f))
	cmd.AddCommand(newCmdAttachableMemories(f))
	cmd.AddCommand(newCmdNodes(f))
	cmd.AddCommand(newCmdInstall(f))
	cmd.AddCommand(newCmdUpdate(f))
	cmd.AddCommand(newCmdUninstall(f))
	cmd.AddCommand(newCmdReinstall(f))
	cmd.AddCommand(newCmdDelete(f))
	cmd.AddCommand(newCmdKey(f))
	cmd.AddCommand(newCmdMember(f))
	cmd.AddCommand(newCmdJoin(f))
	cmd.AddCommand(newCmdLeave(f))
	cmd.AddCommand(newCmdUser(f))
	cmd.AddCommand(newCmdWhoami(f))
	cmd.AddCommand(newCmdAssetUpload(f))
	cmd.AddCommand(newCmdModelGroup(f))
	cmd.AddCommand(newCmdAIConfig(f))
	cmd.AddCommand(newCmdChatbotAiConfig(f))
	cmd.AddCommand(newCmdProperties(f))
	cmd.AddCommand(newCmdAction(f))
	cmd.AddCommand(newCmdPii(f))
	return cmd
}

func newCmdUse(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "set-active <app-ref>",
		Aliases: []string{"use"},
		Short:   "Set the default App context for future invocations",
		Long: `Set the default App stored in ~/.config/amalit/config.toml (or, with a context
active, in that context; it then applies only to that context's server), as
ama:app:<root>:<slug> (canonical), the <root>:<slug> short form, or an App id.
The value is shape-checked before it is stored and kept in canonical form.
Pass an empty string ("") to clear it. A single invocation can override the
default with the global --app flag.`,
		Example: `  amalit app set-active hrn:app:acme.com:eng-team
  amalit app set-active acme.com:eng-team`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := f.Config()
			if err != nil {
				return err
			}
			if args[0] == "" {
				if err := cfg.Unset("app"); err != nil {
					return err
				}
				return output.Write(f.IOStreams, f.JSON, map[string]string{"app": ""}, func(w io.Writer) error {
					_, err := fmt.Fprintln(w, "✓ Cleared default App context"+cmdutil.ContextNote(cfg))
					return err
				})
			}
			appRef, err := cmdutil.CanonicalAppRef("<app-ref>", args[0])
			if err != nil {
				return err
			}
			if err := cfg.Set("app", appRef); err != nil {
				return err
			}
			return output.Write(f.IOStreams, f.JSON, map[string]string{"app": appRef}, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ Default App set to %s%s\n", appRef, cmdutil.ContextNote(cfg))
				return err
			})
		},
	}
}
