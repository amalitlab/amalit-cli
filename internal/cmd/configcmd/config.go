// Package configcmd implements `amalit config ...`.
package configcmd

import (
	"fmt"
	"io"
	"sort"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/urlsec"
)

// shownValue is a saved value as the human text prints it: the server URL goes through urlsec.Redact (no userinfo,
// no query), as 'context show' does; an empty server stays empty and every other key is unchanged. get and --json
// never use it: they return the exact saved value (#4393).
func shownValue(key, value string) string {
	if key == "server" && value != "" {
		return urlsec.Redact(value)
	}
	return value
}

func NewCmdConfig(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config <command>",
		Short: "Read and change this CLI's saved settings (server, default App, memory)",
		Long: `Read and change the settings this CLI saves on your computer, in
~/.config/amalit/config.toml (or $XDG_CONFIG_HOME/amalit/config.toml). They
are local to this machine and user, not stored on the server, and every later
amalit command uses them until you change them.

The keys:
  server       the Hadron server to talk to (default https://api-us.amalit.ai)
  app          default App sent with requests (none by default)
  memory       default memory for commands that take -m/--memory
  spec_memory  default memory for 'amalit spec' commands
  org          active organization
  scope        default search scope for 'amalit search'
  context      active context (set via 'amalit context use'); a context bundles
               server, app, memory, spec_memory, org and scope for one server,
               and while one is active these keys are read from and written to it
  skills.installPrompt  offer skill installation after login (default true)

Start with 'amalit config list' to see every key and its current value. To
remove a saved value, set it to an empty string: amalit config set app ""

Your sign-in token is not a setting and is never stored here: see 'amalit
auth'. Several keys have a dedicated command that checks the value first
('app set-active', 'memory set-active', 'org use', 'scope use', 'spec use');
'config set' stores what you give it without checking it against the server.`,
	}
	cmd.AddCommand(newCmdGet(f))
	cmd.AddCommand(newCmdSet(f))
	cmd.AddCommand(newCmdList(f))
	return cmd
}

func newCmdGet(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <key>",
		Short: "Print one saved setting",
		Long: `Print the current value of one setting: server, app, memory, spec_memory,
org, scope or skills.installPrompt ('amalit config --help' explains each).

A key that was never set prints an empty line, except server, which prints
the default (https://api-us.amalit.ai), and skills.installPrompt (true). It prints the saved value only: the
AMALIT_SERVER environment variable and the --server flag are not applied. An
unknown key is refused with the list of known keys (exit 2). 'context' prints
the context this command uses (--context and AMALIT_CONTEXT win over the saved
choice); empty when there is none.

--json prints one object with the key and its value as a string:
{"server": "https://api-us.amalit.ai"}.`,
		Example: `  amalit config get server
  amalit config get app --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := f.Config()
			if err != nil {
				return err
			}
			value, err := cfg.Get(args[0])
			if err != nil {
				return err
			}
			return output.Write(f.IOStreams, f.JSON, map[string]string{args[0]: value}, func(w io.Writer) error {
				_, err := fmt.Fprintln(w, value)
				return err
			})
		},
	}
}

func newCmdSet(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Save a setting for every later command",
		Long: `Save a setting in ~/.config/amalit/config.toml (server, app, memory, spec_memory, org
and scope go into the active context when one is set, and apply only to its server). Every later amalit command
on this machine uses it until you change it; the --server and --app flags still
override it for a single command.

<key> is one of server, app, memory, spec_memory, org, scope or
skills.installPrompt ('amalit config --help' explains each); an unknown key is
refused with the list of known keys (exit 2). <value> is stored as given: a server URL, an App id or
hrn:app:<root>:<slug>, a memory id or URN, an organization root, or a scope
name. skills.installPrompt accepts true or false (false silences the login
skills offer). App values are checked for shape; nothing is checked against the server.
The dedicated commands ('app set-active', 'memory set-active', 'org use',
'scope use', 'spec use') check the value first; prefer them.

To remove a saved value, set it to an empty string (""): the key is dropped
from the file, server returns to its default, and skills.installPrompt returns
to true. Removing prints '✓ <key> = ' with nothing after the equals sign.

On success it prints '✓ <key> = <value>', followed by '(in context <name>)'
while a context is active; a server URL is shown without its user:password@ and
query, as 'context show' does. With --json, an object with the key and the exact
value as stored: {"<key>": "<value>"}. While a context is active a value saved into it is
applied only to its own server, so a read under --server naming another host
does not show the value just written. <value> for server must be an http(s) URL
with a host (exit 2 otherwise).`,
		Example: `  amalit config set server https://hadron.internal.example
  amalit config set app hrn:app:acme.com:support
  amalit config set app ""`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := f.Config()
			if err != nil {
				return err
			}
			key, value := args[0], args[1]
			if key == "app" && value != "" {
				// The same gate `amalit app set-active` applies: a value that
				// cannot name an App must not be stored to fail on every later
				// command (#540).
				if value, err = cmdutil.CanonicalAppRef("<value>", value); err != nil {
					return err
				}
			}
			if err := cfg.Set(key, value); err != nil {
				return err
			}
			// Only a key a context can hold lands in it; skills.installPrompt and context are machine-wide.
			note := ""
			if config.IsContextKey(key) {
				note = cmdutil.ContextNote(cfg)
			}
			return output.Write(f.IOStreams, f.JSON, map[string]string{key: value}, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ %s = %s%s\n", key, shownValue(key, value), note)
				return err
			})
		},
	}
}

func newCmdList(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List every setting and its current value",
		Long: `List every setting (server, app, memory, spec_memory, org, scope and
skills.installPrompt) with its saved value. A key that was never set shows
empty, except server (the default URL) and skills.installPrompt (true). It shows
the saved values only: the AMALIT_SERVER environment variable and the --server flag are not applied.

This does not read the sign-in credential store ('amalit auth' keeps that).
It does show the server URL and the App, memory and org you work with.
Review the saved values before sharing them: a server URL or another setting
can itself contain sensitive information.

The text shows a server URL without its user:password@ and query (as 'context
show' does); 'amalit config get server' and --json print the exact saved value.

--json prints one object of every key to its exact value. Every value is a
string, including skills.installPrompt ("true", not true).`,
		Example: `  amalit config list
  amalit config list --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := f.Config()
			if err != nil {
				return err
			}
			all := cfg.All()
			return output.Write(f.IOStreams, f.JSON, all, func(w io.Writer) error {
				keys := make([]string, 0, len(all))
				for k := range all {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				t := output.NewTable(w)
				for _, k := range keys {
					t.Row(output.SafeCell(k), output.SafeCell(shownValue(k, all[k])))
				}
				return t.Flush()
			})
		},
	}
}
