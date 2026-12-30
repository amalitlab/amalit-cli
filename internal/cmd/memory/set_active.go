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
		Short:   "Set the default memory for node, edge, comment, object, asset upload, spec and coding commands",
		Long: `Save a default memory in ~/.config/amalit/config.toml. Pass "" to clear it. With a context active (amalit context), the value is saved in that context, which applies it only to its own server.

A command that takes -m/--memory to name the one memory a bare <loc> (a node's
path inside its memory, without the hrn:node: prefix) or a write lands in uses
it when you leave -m out; -m always wins, and a full node URN
names its own memory and is never overridden. Those are the node commands that
take a bare <loc> or a target memory (create, get, update, delete, move, merge,
clone, export and the rest of that kind, and match-paths), edge create and
edge list <node>, comment, object create and find, and asset upload; spec
commands first take a memory set with amalit spec use, and coding commands
first take the repository's own coding config. The command says so on stderr
("note: using active memory ..."), never on stdout, so --json is unchanged,
and a delete's confirmation names the memory it will delete in.

Commands where -m only narrows a list ignore it, so a saved memory never
silently shrinks a result: node list, edge list without a node, asset list,
search and every other command, such as node import. Give those -m or a full
URN.

replace text uses it only where it already needs a memory: for a bare --node
loc, and for --prefix. A saved memory is never the selection, so replace with
no --node and no -m is still refused; name the memory with -m to rewrite a
whole one. Its confirmation names the memory and says it is the saved default.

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
