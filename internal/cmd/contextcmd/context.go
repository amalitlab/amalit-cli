// Package contextcmd implements `amalit context ...`: named bundles of server,
// App, memory, org and scope, so one machine can work with several servers.
package contextcmd

import (
	"fmt"
	"io"
	"net/url"
	"sort"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/urlsec"
)

// NewCmdContext builds the `context` group.
func NewCmdContext(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "context <command>",
		Short: "Work with several Hadron servers: named contexts of server, App, memory and org",
		Long: `A context is a named set of settings for one server: server, app, memory,
spec_memory, org and scope. Contexts are saved in ~/.config/amalit/config.toml
beside the machine-wide settings. Sign-in tokens are kept per server, so each
context uses the login you made for its server. AMALIT_TOKEN, when set, still
wins over every stored login and is sent to whichever server the command uses.

Which context a command uses, first match wins:
  --context <name>          this command only
  AMALIT_CONTEXT=<name>     this process (and a launchd or systemd unit)
  amalit context use <name> saved for every later command
With none of them the top-level settings apply, as before. --server and the
AMALIT_SERVER variable still override the context's server.

While a context is active, the commands that save a setting ('app set-active',
'memory set-active', 'org use', 'scope use', 'spec use', 'config set') write
into that context, so a setting made for one server never leaks into another.
A saved setting belongs to a server: a context applies its settings only to
its own server, and the machine-wide ones only to the default server, so a
context for a second server never receives the first one's App, memory or org.
A context name that does not exist is refused; it never falls back to the
default server. 'amalit context use --none' clears a stale saved name.

  amalit context add team --server https://srv.hadronmemory.com
  amalit context use team
  amalit --context us memory list`,
	}
	cmd.AddCommand(newCmdList(f), newCmdShow(f), newCmdAdd(f), newCmdUse(f), newCmdRm(f))
	return cmd
}

// shown copies a context's values for display: the server URL is redacted (userinfo and query never printed), as in
// the list table. The saved file keeps the real value.
func shown(vals map[string]string) map[string]string {
	out := make(map[string]string, len(vals))
	for k, v := range vals {
		if k == "server" {
			v = urlsec.Redact(v)
		}
		out[k] = v
	}
	return out
}

type contextDTO struct {
	Name   string            `json:"name"`
	Active bool              `json:"active"`
	Values map[string]string `json:"values"`
}

func newCmdList(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the saved contexts and mark the active one",
		Long: `List the saved contexts with their server, and mark the one this command
would use (from --context, AMALIT_CONTEXT or the saved choice). With no context
defined it prints nothing but the header.

--json prints an array of {"name", "active", "values"}; values holds the
settings the context sets, as strings. The array is [] when there are none.`,
		Example: `  amalit context list
  amalit context list --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := f.ConfigLenient()
			if err != nil {
				return err
			}
			all := cfg.Contexts()
			names := make([]string, 0, len(all))
			for n := range all {
				names = append(names, n)
			}
			sort.Strings(names)
			dtos := []contextDTO{}
			for _, n := range names {
				dtos = append(dtos, contextDTO{Name: n, Active: n == cfg.ActiveContext(), Values: shown(all[n])})
			}
			return output.Write(f.IOStreams, f.JSON, dtos, func(w io.Writer) error {
				t := output.NewTable(w)
				t.Row("", "NAME", "SERVER")
				for _, d := range dtos {
					mark := ""
					if d.Active {
						mark = "*"
					}
					t.Row(mark, output.SafeCell(d.Name), output.SafeCell(urlsec.Redact(d.Values["server"])))
				}
				return t.Flush()
			})
		},
	}
}

func newCmdShow(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "show [name]",
		Short: "Show one context's settings (default: the active one)",
		Long: `Print every setting a context holds. With no name it shows the active
context; with none active it is refused (exit 2).

Text starts with 'context <name>' and marks the active one; --json prints
{"name", "active", "values"}. The server URL is shown without credentials or query.`,
		Example: `  amalit context show team`,
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := f.ConfigLenient()
			if err != nil {
				return err
			}
			name := cfg.ActiveContext()
			if len(args) == 1 {
				name = args[0]
			}
			if name == "" {
				return exitcode.Newf(exitcode.Usage, "no context is active; name one (see 'amalit context list')")
			}
			vals, ok := cfg.Contexts()[name]
			if !ok {
				return exitcode.Newf(exitcode.NotFound, "that context does not exist (see 'amalit context list')")
			}
			dto := contextDTO{Name: name, Active: name == cfg.ActiveContext(), Values: shown(vals)}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				active := ""
				if dto.Active {
					active = " (active)"
				}
				if _, err := fmt.Fprintf(w, "context %s%s\n", output.SafeCell(name), active); err != nil {
					return err
				}
				t := output.NewTable(w)
				for _, k := range config.ContextKeys {
					if v := dto.Values[k]; v != "" {
						t.Row(output.SafeCell(k), output.SafeCell(v))
					}
				}
				return t.Flush()
			})
		},
	}
}

func newCmdAdd(f *cmdutil.Factory) *cobra.Command {
	var server, app, memory, specMemory, org, scope string
	cmd := &cobra.Command{
		Use:   "add <name> --server <url> [--app ..] [--memory ..] [--org ..] [--scope ..]",
		Short: "Create a context, or change the settings you name on an existing one",
		Long: `Create a context, or change the settings named by flags on an existing one
(a setting you do not name is kept). A new context needs --server. The name is
lowercase letters, digits, '-' or '_'. Nothing is checked against the server,
and this does not select the context: run 'amalit context use <name>' for that.
Sign in to the server with 'amalit auth login --server <url>' (or
'--context <name>').

Prints '✓ context <name> saved (not selected …)'; --json prints {"name", "values"}
(the server URL is shown without credentials or query).`,
		Example: `  amalit context add team --server https://srv.hadronmemory.com --app hrn:app:hadronmemory.com:hadron-dev-team
  amalit context add us --server https://api-us.amalit.ai`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := f.ConfigLenient()
			if err != nil {
				return err
			}
			name := args[0]
			if !config.ValidContextName(name) {
				return exitcode.Newf(exitcode.Usage, "a context name must be lowercase letters, digits, '-' or '_' (up to 40; the value is not shown)")
			}
			_, exists := cfg.Contexts()[name]
			if !exists && server == "" {
				return exitcode.Newf(exitcode.Usage, "a new context needs --server <url>")
			}
			if server != "" {
				u, perr := url.Parse(server)
				if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					return exitcode.Newf(exitcode.Usage, "--server must be an http(s) URL with a host (the value is not shown)")
				}
			}
			if app != "" {
				if app, err = cmdutil.CanonicalAppRef("--app", app); err != nil {
					return err
				}
			}
			for _, kv := range [][2]string{{"server", server}, {"app", app}, {"memory", memory}, {"spec_memory", specMemory}, {"org", org}, {"scope", scope}} {
				if kv[1] == "" {
					continue
				}
				if err := cfg.SetContext(name, kv[0], kv[1]); err != nil {
					return err
				}
			}
			vals := cfg.Contexts()[name]
			if vals == nil {
				vals = map[string]string{}
			}
			return output.Write(f.IOStreams, f.JSON, map[string]any{"name": name, "values": shown(vals)}, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ context %s saved (not selected; run 'amalit context use %s')\n", output.SafeCell(name), output.SafeCell(name))
				return err
			})
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "Hadron server base URL for the context")
	cmd.Flags().StringVar(&app, "app", "", "default App for the context")
	cmd.Flags().StringVar(&memory, "memory", "", "default memory for the context")
	cmd.Flags().StringVar(&specMemory, "spec-memory", "", "default spec memory for the context")
	cmd.Flags().StringVar(&org, "org", "", "active organization for the context")
	cmd.Flags().StringVar(&scope, "scope", "", "default search scope for the context")
	return cmd
}

func newCmdUse(f *cmdutil.Factory) *cobra.Command {
	var none bool
	cmd := &cobra.Command{
		Use:   "use <name> | --none",
		Short: "Save a context as the one every later command uses",
		Long: `Save the context as the active one in config.toml. A context that does not
exist is refused (exit 4). --none clears the saved choice, which also repairs a
saved name whose context was removed by hand. AMALIT_CONTEXT and --context
still win over the saved choice for a single process or command.

Prints '✓ context <name>' (or '✓ no context'); --json prints {"context": "<name>"}.`,
		Example: `  amalit context use team
  amalit context use --none`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if none == (len(args) == 1) {
				return exitcode.Newf(exitcode.Usage, "give a context name, or --none (not both)")
			}
			cfg, err := f.ConfigLenient()
			if err != nil {
				return err
			}
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			if err := cfg.SetActiveContext(name); err != nil {
				return err
			}
			return output.Write(f.IOStreams, f.JSON, map[string]string{"context": name}, func(w io.Writer) error {
				if name == "" {
					_, err := fmt.Fprintln(w, "✓ no context")
					return err
				}
				_, err := fmt.Fprintf(w, "✓ context %s\n", output.SafeCell(name))
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&none, "none", false, "clear the saved context")
	return cmd
}

func newCmdRm(f *cmdutil.Factory) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "rm <name> [--yes]",
		Short: "Delete a context (its sign-in token is not touched)",
		Long: `Delete the context from config.toml. If it was the saved active context the
choice is cleared. Sign-in tokens belong to the server, not the context, and
stay: use 'amalit auth logout --server <url>' to remove one. Asks to confirm on
a terminal; elsewhere it needs --yes. A context that does not exist is exit 4.`,
		Example: `  amalit context rm old --yes`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := f.ConfigLenient()
			if err != nil {
				return err
			}
			if _, ok := cfg.Contexts()[args[0]]; !ok {
				return exitcode.Newf(exitcode.NotFound, "that context does not exist (see 'amalit context list')")
			}
			if err := cmdutil.ConfirmDeletion(f.IOStreams, yes, "context "+args[0]); err != nil {
				return err
			}
			if err := cfg.RemoveContext(args[0]); err != nil {
				return err
			}
			return output.Write(f.IOStreams, f.JSON, map[string]string{"removed": args[0]}, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ removed context %s\n", output.SafeCell(args[0]))
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation")
	return cmd
}
