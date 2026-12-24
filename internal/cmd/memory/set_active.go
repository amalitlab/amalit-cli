package memory

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

func newCmdSetActive(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "set-active <memoryRef>",
		Aliases: []string{"use"},
		Short:   "Set the default memory for spec and coding commands",
		Long: `Save a default memory in ~/.config/amalit/config.toml. Pass "" to clear it. With a context active (amalit context), the value is saved in that context, which applies it only to its own server.

Only the spec and coding commands use it, and only when you leave out their
-m/--memory and nothing closer is set: spec commands first take a memory set
with amalit spec use, coding commands first take the repository's own coding
config. Other commands, such as node, edge and search, ignore it: give them -m
or a full URN.

To create a memory and make it the default: memory set --org <org> --name
<name> prints the new URN; pass that URN here.`,
		Example: `  amalit memory set-active hrn:mem:us.amalit.ai:dev
  amalit memory set-active hrn:mem:acme.com:kb
  amalit memory set-active ""  # clear the default`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := f.Config()
			if err != nil {
				return err
			}
			if args[0] == "" {
				if err := cfg.Unset("memory"); err != nil {
					return err
				}
				return output.Write(f.IOStreams, f.JSON, map[string]string{"memory": ""}, func(w io.Writer) error {
					_, err := fmt.Fprintln(w, "✓ Cleared default memory context"+cmdutil.ContextNote(cfg))
					return err
				})
			}
			if err := cfg.Set("memory", args[0]); err != nil {
				return err
			}
			return output.Write(f.IOStreams, f.JSON, map[string]string{"memory": args[0]}, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ Default memory set to %s%s\n", args[0], cmdutil.ContextNote(cfg))
				return err
			})
		},
	}
}
