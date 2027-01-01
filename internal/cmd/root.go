// Package cmd assembles the amalit command tree and owns the single
// error → exit-code → rendering path.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/build"
	accesscmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/access"
	admincmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/admin"
	agentcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/agent"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
	aiconfigcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/aiconfig"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/apicmd"
	appcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/app"
	assetcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/asset"
	authcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/auth"
	automationcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/automation"
	billingcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/billing"
	calendarcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/calendar"
	channelcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/channel"
	chatcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/chat"
	codingcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/coding"
	commentcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/comment"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/configcmd"
	connectioncmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/connection"
	contextcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/contextcmd"
	conversationcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/conversation"
	discoverycmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/discovery"
	drivecmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/drive"
	edgecmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/edge"
	emailcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/email"
	grantcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/grant"
	hacmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/ha"
	mcpservercmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/mcpserver"
	memorycmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/memory"
	nodecmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/node"
	objectcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/object"
	orcacmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	orgcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/org"
	policycmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/policy"
	questioncmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/question"
	quotacmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/quota"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/replacecmd"
	runcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/run"
	schedulecmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/schedule"
	scopecmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/scope"
	searchcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/search"
	secretcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/secret"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/serverinfo"
	skillcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/skill"
	slackcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/slack"
	speccmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/spec"
	taskcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/task"
	teamcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	telegramcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/telegram"
	tickercmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/ticker"
	ticketcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/ticket"
	upgradecmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/upgrade"
	usagecmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/usage"
	usercmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/user"
	versioncmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/version"
	webhookcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/webhook"
	webpollcmd "github.com/amalitlab/amalit-cli/v2/internal/cmd/webpoll"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

func NewRootCmd(f *cmdutil.Factory) *cobra.Command {
	f.GraphQLRequestContext = teamcmd.AuthoredWriteContext(f)
	f.GraphQLRequestGuard = teamcmd.ForeignBindingGuard()
	f.WorkerWriteSession = teamcmd.WorkerWriteSession(f)
	f.WorkerSessionIfBound = teamcmd.WorkerSessionIfBound(f)
	f.BindingSnapshot = teamcmd.BindingSnapshot(f)
	f.SessionBinding = teamcmd.SessionCredentialBinding()
	f.TaskUseClaim = teamcmd.TaskUseClaim(f)
	f.NoteApprovingAsPerson = teamcmd.ApprovalAsPersonNote(f)
	f.InstructedContext = teamcmd.CredentialInstructionContext(f)
	f.BeginServerTargetInstructedWrite = teamcmd.BeginServerTargetInstructedWrite(f)
	begin := teamcmd.BeginInstructedWrite(f)
	f.BeginInstructedWrite = func(ctx context.Context) func(context.Context, string, string) (context.Context, bool, error) {
		return begin(ctx)
	}
	var unlock cmdutil.UnlockFlags
	root := &cobra.Command{
		Use:   "amalit <command> <subcommand>",
		Short: "The Hadron platform CLI",
		Long: `Read and write your Hadron memory from the command line. A memory is a
collection of notes (nodes) joined by links (edges); an App bundles memories,
agents and settings for a team or product.

Getting started:
  amalit auth login          sign in (opens your browser)
  amalit auth status         check that you are signed in (needs the network)
  amalit server-info         check the server answers (works signed out)
  amalit memory list         see the memories you can read
  amalit search "<words>"    find notes across them

Which server, App and memory a command uses: by default the hosted server
(https://api-us.amalit.ai) and no App. A setting saved with
'amalit config set' (or 'app set-active', 'memory set-active', 'org use',
'scope use') applies to every later command until you change it, including
the saved org and search scope; 'amalit config list' shows them. The --server
and --app flags override the saved setting for one command; the AMALIT_SERVER
environment variable overrides the saved server too. To work with several
servers, save one 'amalit context' per server and pick it with --context,
AMALIT_CONTEXT or 'amalit context use'.

The saved memory ('memory set-active') fills in -m for the node, edge,
comment, object and asset upload commands that take -m to name the memory of
a bare loc (a node's path inside its memory) or of a write. spec and coding
commands use it too, after their own settings ('spec use', the repository's
coding config). List commands, search and the rest ignore it.

--json prints machine-readable JSON instead of text on commands that have a
JSON form (most do); 'amalit agentic-usage' documents every shape. -v and
--version print the same line as 'amalit version'.

If this directory was bound to a named worker with 'amalit team session
start' (an automated teammate on a shared team), your node and edge writes
are also recorded against that worker once the binding is verified. If you
never ran that command, this does not apply to you.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		// #914's ended-binding check is armed HERE, on the root that actually
		// runs, after its flags (--server) are parsed. Not at construction:
		// Execute also builds probe roots (unknown-subcommand, --json), each
		// with a fresh Factory, and arming at construction let the last probe
		// win, so a real run checked through a Factory that never saw
		// --server. No subcommand defines its own PersistentPreRun, so this
		// one always runs.
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			// hadron-cli#1234: read every --unlock passphrase BEFORE anything
			// can send a request, and put the keys on THIS invocation's
			// context only (ruling 0129: per invocation, never cached).
			unlock.FilesSet = cmd.Flags().Changed("unlock-passphrase-file")
			unlock.StdinSet = cmd.Flags().Changed("unlock-passphrase-stdin")
			keys, err := cmdutil.ResolveUnlock(f.IOStreams, unlock)
			if err != nil {
				return err
			}
			if len(keys) > 0 {
				ctx, err := api.WithMemoryKeys(cmd.Context(), keys)
				if err != nil {
					return err
				}
				cmd.SetContext(ctx)
			}
			// cli#4537: --as-me (this root's, or a command's own of that name) is the person's explicit "this command is mine":
			// the worker session's credential is not sent for it.
			// --as-person (team host issue/consent, worker onboard) is the same statement under its older name.
			for _, name := range []string{"as-me", "as-person"} {
				if fl := cmd.Flags().Lookup(name); fl != nil && fl.Value.String() == "true" {
					f.AsMe = true
				}
			}
			teamcmd.InstallEndedBindingCheck(f)
			return nil
		},
		// #393: `--version` and `-v` are what a human reaches for first —
		// setting Version registers both (cobra takes the free `v` shorthand),
		// and the template reproduces `amalit version`'s human line so the two
		// spellings agree. `amalit version` stays the fuller surface (--json,
		// Go/OS/arch); this is the quick spelling. Output routes through the
		// factory streams (SetOut/SetErr below) so it is not written straight
		// to os.Stdout.
		Version: build.Display().Version,
	}
	root.SetVersionTemplate(versionTemplate(build.Display()))
	root.SetOut(f.IOStreams.Out)
	root.SetErr(f.IOStreams.ErrOut)

	root.PersistentFlags().BoolVar(&f.JSON, "json", false, "output JSON instead of text")
	root.PersistentFlags().StringVar(&f.ServerFlag, "server", "", "Hadron server base URL (overrides config)")
	root.PersistentFlags().StringVar(&f.ContextFlag, "context", "", "named context to use for this invocation (see 'amalit context'; AMALIT_CONTEXT also selects one)")
	root.PersistentFlags().Bool("as-me", false, "run this command as yourself, with your own token, even in a worktree bound to a worker session (the session's credential is not sent)")
	root.PersistentFlags().StringVar(&f.AppFlag, "app", "", "App context for this invocation: hrn:app:<root>:<slug>, <root>:<slug>, or an App id (overrides config)")
	// hadron-cli#1234, ruling 0129: no flag takes the passphrase itself.
	root.PersistentFlags().StringArrayVar(&unlock.Memories, "unlock", nil, "read an encrypted memory you own for this invocation (repeatable, up to 8); the passphrase is prompted, never an argument")
	root.PersistentFlags().StringArrayVar(&unlock.Files, "unlock-passphrase-file", nil, "file holding the --unlock passphrase, one per --unlock in the same order; refused unless only you can read it (chmod 600)")
	root.PersistentFlags().BoolVar(&unlock.Stdin, "unlock-passphrase-stdin", false, "read the passphrase for a single --unlock memory from stdin")

	root.SetFlagErrorFunc(flagErrorWithoutValue)

	root.AddCommand(admincmd.NewCmdAdmin(f))
	root.AddCommand(authcmd.NewCmdAuth(f))
	root.AddCommand(memorycmd.NewCmdMemory(f))
	root.AddCommand(usagecmd.NewCmdUsage(f))
	root.AddCommand(nodecmd.NewCmdNode(f))
	root.AddCommand(objectcmd.NewCmdObject(f))
	root.AddCommand(assetcmd.NewCmdAsset(f))
	root.AddCommand(searchcmd.NewCmdSearch(f))
	root.AddCommand(discoverycmd.NewCmdFind(f))
	root.AddCommand(discoverycmd.NewCmdMarketplace(f))
	root.AddCommand(edgecmd.NewCmdEdge(f))
	root.AddCommand(commentcmd.NewCmd(f, commentcmd.ConnectGraphQL(f)))
	task := taskcmd.NewCmdTask(f)
	task.AddCommand(teamcmd.NewCmdTaskUse(f))
	root.AddCommand(task)
	root.AddCommand(chatcmd.NewCmdChat(f))
	root.AddCommand(conversationcmd.NewCmdConversation(f))
	root.AddCommand(channelcmd.NewCmdChannel(f))
	root.AddCommand(replacecmd.NewCmdReplace(f))
	root.AddCommand(speccmd.NewCmdSpec(f))
	root.AddCommand(questioncmd.NewCmdQuestion(f))
	root.AddCommand(questioncmd.NewCmdRetiredDecision(f))
	root.AddCommand(skillcmd.NewCmdSkill(f))
	root.AddCommand(codingcmd.NewCmdCoding(f))
	root.AddCommand(appcmd.NewCmdApp(f))
	root.AddCommand(automationcmd.NewCmdAutomation(f))
	root.AddCommand(orgcmd.NewCmdOrg(f))
	root.AddCommand(scopecmd.NewCmdScope(f))
	root.AddCommand(agentcmd.NewCmdAgent(f))
	root.AddCommand(orcacmd.NewCmdOrca(f))
	root.AddCommand(teamcmd.NewCmdTeam(f))
	root.AddCommand(telegramcmd.NewCmdTelegram(f))
	root.AddCommand(tickercmd.NewCmdTicker(f))
	root.AddCommand(usercmd.NewCmdUser(f))
	root.AddCommand(usercmd.NewCmdProfile(f))
	root.AddCommand(accesscmd.NewCmdAccess(f))
	root.AddCommand(aiconfigcmd.NewCmdAiConfig(f))
	root.AddCommand(billingcmd.NewCmdBilling(f))
	root.AddCommand(runcmd.NewCmdRun(f))
	root.AddCommand(schedulecmd.NewCmdSchedule(f))
	root.AddCommand(webhookcmd.NewCmdWebhook(f))
	root.AddCommand(ticketcmd.NewCmdTicket(f))
	root.AddCommand(grantcmd.NewCmdGrant(f))
	root.AddCommand(policycmd.NewCmdPolicy(f))
	root.AddCommand(quotacmd.NewCmdQuota(f))
	root.AddCommand(connectioncmd.NewCmdConnection(f))
	root.AddCommand(hacmd.NewCmdHa(f))
	root.AddCommand(emailcmd.NewCmdEmail(f))
	root.AddCommand(slackcmd.NewCmdSlack(f))
	root.AddCommand(drivecmd.NewCmdDrive(f))
	root.AddCommand(calendarcmd.NewCmdCalendar(f))
	root.AddCommand(mcpservercmd.NewCmdMcpServer(f))
	root.AddCommand(webpollcmd.NewCmdWebPoll(f))
	root.AddCommand(secretcmd.NewCmdSecret(f))
	root.AddCommand(configcmd.NewCmdConfig(f))
	root.AddCommand(apicmd.NewCmdAPI(f))
	root.AddCommand(versioncmd.NewCmdVersion(f))
	root.AddCommand(upgradecmd.NewCmdUpgrade(f))
	root.AddCommand(serverinfo.NewCmdServerInfo(f))
	root.AddCommand(contextcmd.NewCmdContext(f))
	root.AddCommand(agentic.NewCmdAgenticUsage(f))

	installAuthoredWith(root, f)
	installNodeWriteWarnings(root, f)
	describeGeneratedCommands(root)
	return root
}

// describeGeneratedCommands replaces cobra's stock text on `help` and
// `completion` with text a user can act on (#1056). Cobra adds both lazily at
// execute time; initializing them here lets the text be set, and cobra then
// reuses them rather than adding its own.
func describeGeneratedCommands(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		switch c.Name() {
		case "help":
			c.Short = "Show help for any command"
			c.Long = `Show the help page for a command. 'amalit help <command>' and
'amalit <command> --help' print the same page; every command takes --help.

For the full reference an AI assistant uses (every command, the --json shapes
and exit codes), see 'amalit agentic-usage'.`
			c.Example = `  amalit help node create
  amalit node create --help`
		case "completion":
			c.Short = "Print a tab-completion script for your shell"
			c.Long = `Print a script that lets your shell complete amalit commands and flags
when you press Tab. It only prints the script; nothing changes until you load
it. Run 'amalit completion <shell> --help' for how to install it in bash, zsh,
fish or powershell. 'echo $SHELL' tells you which shell you use.`
			describeBashCompletion(c)
			describeZshCompletion(c)
		}
	}
}

// describeBashCompletion replaces cobra's install steps for bash, which
// redirect into /etc/bash_completion.d/ without saying that only root can
// write there (#2539).
func describeBashCompletion(completion *cobra.Command) {
	for _, c := range completion.Commands() {
		if c.Name() != "bash" {
			continue
		}
		c.Long = `Print the bash completion script for amalit.

The script needs the 'bash-completion' package. If it is not installed, get it
from your operating system's package manager.

To load completions in your current shell session:

	source <(amalit completion bash)

To load them in every new session, do one of the following once.

Linux, for your user only (no root needed; bash-completion 2.11 or later):

	mkdir -p ~/.local/share/bash-completion/completions
	amalit completion bash > ~/.local/share/bash-completion/completions/amalit

Linux, for every user. Only root can write to /etc/bash_completion.d/, so a
plain '>' redirect there is refused; write the file through sudo:

	amalit completion bash | sudo tee /etc/bash_completion.d/amalit > /dev/null

macOS:

	amalit completion bash > $(brew --prefix)/etc/bash_completion.d/amalit

With an older version of bash-completion, the per-user path is not searched:
use the root-owned /etc line above, or add 'source <(amalit completion bash)'
to your ~/.bashrc.

Then start a new shell.`
	}
}

// describeZshCompletion replaces cobra's zsh steps, whose Linux line writes to
// the first fpath directory without saying that this is usually a system
// directory only root can write (#2539).
func describeZshCompletion(completion *cobra.Command) {
	for _, c := range completion.Commands() {
		if c.Name() != "zsh" {
			continue
		}
		c.Long = `Print the zsh completion script for amalit.

If shell completion is not already enabled in your environment, enable it once:

	echo "autoload -U compinit; compinit" >> ~/.zshrc

To load completions in your current shell session:

	source <(amalit completion zsh)

To load them in every new session, do one of the following once.

Linux, for your user only (no root needed). Put the script in a directory of
your own and add that directory to fpath in ~/.zshrc, before the compinit line:

	mkdir -p ~/.zfunc
	amalit completion zsh > ~/.zfunc/_amalit
	fpath=(~/.zfunc $fpath)

Linux, for every user. The first fpath directory is often a system
directory that usually needs root, so a plain '>' redirect there can be refused;
write the file through sudo:

	amalit completion zsh | sudo tee "${fpath[1]}/_amalit" > /dev/null

macOS:

	amalit completion zsh > $(brew --prefix)/share/zsh/site-functions/_amalit

Then start a new shell.`
	}
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	f := cmdutil.NewFactory()
	root := NewRootCmd(f)

	// Neither check runs for a command that reads no settings, so a person who is
	// told to rename a variable, or whose copy failed, can still read --help,
	// `version`, the contract and tab completion (#4130).
	if readsSettings(root, os.Args[1:]) {
		// An old HADRON_* setting would otherwise be ignored without a word (#4130).
		if err := legacyEnvRefusal(os.LookupEnv); err != nil {
			f.JSON = argsWantJSON(os.Args[1:])
			return renderError(f, err)
		}

		// The first amalit run on a machine copies hadron's directories (#4130).
		if err := migrateFromHadron(config.MigrateFromLegacy, f.IOStreams.ErrOut); err != nil {
			f.JSON = argsWantJSON(os.Args[1:])
			return renderError(f, err)
		}
	}

	// Catch an unknown subcommand before cobra dispatches — it would
	// otherwise print the group's help and exit 0 (#232). This runs
	// before cobra binds --json, so take that from the probe.
	if jsonOut, err := checkUnknownSubcommand(os.Args[1:]); err != nil {
		f.JSON = jsonOut
		return renderError(f, err)
	}

	err := root.Execute()
	if err == nil {
		writeDeliveryFooter(f)
		return exitcode.OK
	}

	return renderFailure(f, os.Args[1:], err)
}

// writeDeliveryFooter prints the one messages-waiting line (cli#1084) on
// stderr after a SUCCESSFUL command, for text and --json alike. It never
// touches stdout, the result or the exit status; a failed command never gets
// one, and only a positive exact count is shown.
func writeDeliveryFooter(f *cmdutil.Factory) {
	n, ok := f.DeliveryPending.Count()
	if !ok || n <= 0 {
		return
	}
	noun := "messages"
	if n == 1 {
		noun = "message"
	}
	_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "%d %s waiting; pull with amalit team chat inbox\n", n, noun)
}

// renderFailure is the post-Execute half of the failure path, extracted so a
// test can measure the WIRING rather than only the helpers it calls.
//
// That extraction is the point, not tidiness: a test that calls jsonRequested
// itself and then hands the result to renderError passes whether or not
// anything actually connects the two — which is what mine did until removing
// the binding below failed to turn it red. Same reasoning as exitCodeFor's
// extraction for #533, one function over.
//
// A FLAG-parse failure never binds --json (#334): cobra aborts the parse at the
// bad flag, so f.JSON is still false and the envelope would degrade to plain
// text — leaving `--json` a promise with a hole in it, since a script that has
// switched to parsing JSON meets raw prose the first time someone typos a flag.
// Unknown SUBCOMMANDS were already covered by the probe in Execute taking
// --json for itself; this is the same remedy one layer down.
//
// Consulted ONLY when f.JSON is already false, so a successful bind always wins
// and this can never turn --json off.
func renderFailure(f *cmdutil.Factory, args []string, err error) int {
	if !f.JSON {
		f.JSON = jsonRequested(args)
	}
	return renderError(f, err)
}

// jsonRequested reports whether --json appears among args, by an ARITY-AWARE
// WALK of the TARGET COMMAND'S OWN FLAGS.
//
// A scan for the literal string is what this looks like it should be, and it is
// wrong: `--json` can be the VALUE of another flag (`-m --json`, `--name
// --json`), and a substring match would switch a caller into JSON output who
// never asked for it.
//
// But parsing against a bare flagset holding only `json` is wrong for the SAME
// reason, which is worth writing down — my first version did exactly that and
// this function's own test caught it. pflag can only tell a flag from a value
// when it knows the flag takes one, so with `-m` undefined, `-m --json` parses
// `--json` as a flag and the false positive comes straight back. The knowledge
// lives on the target command, so this resolves it first, the way
// checkUnknownSubcommand does.
//
// And PARSING against those flags is wrong too, which took a reviewer to see:
// pflag stops at the first error, so `--limit nope --json` dies converting the
// int and reports no --json — on exactly the malformed-value failure this probe
// exists to render. Hence a walk that reads only arity.
func jsonRequested(args []string) bool {
	root := NewRootCmd(cmdutil.NewFactory())
	target, rest, err := root.Find(args)
	if err != nil || target == nil {
		target, rest = root, args
	}
	target.InitDefaultHelpFlag()
	flags := target.Flags()

	// A WALK, not a parse. pflag stops at the first error, so parsing cannot
	// answer this: `--limit nope --json` dies converting "nope" to an int and
	// reports no --json at all (PR #585 review, @copilot) — and a malformed
	// flag VALUE is precisely when this probe runs, since that is one of the
	// failures it exists to render. The walk needs only arity, which the
	// command's flag definitions supply even when parsing them fails.
	takesValue := func(f *pflag.Flag) bool { return f != nil && f.Value.Type() != "bool" }
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch {
		case a == "--":
			// Everything after this is positional, including a literal --json.
			return false
		case a == "--json":
			return true
		case strings.HasPrefix(a, "--json="):
			v, perr := strconv.ParseBool(strings.TrimPrefix(a, "--json="))
			return perr == nil && v
		case strings.HasPrefix(a, "--"):
			name := strings.TrimPrefix(a, "--")
			if strings.Contains(name, "=") {
				continue // --flag=value carries its own value
			}
			if takesValue(flags.Lookup(name)) {
				i++ // the next token is this flag's VALUE, not a flag
			}
		case len(a) > 1 && a[0] == '-':
			// Only a lone shorthand can consume the next token; a cluster
			// (-abc) ends in a value-taking flag at most, and mis-skipping one
			// token here costs nothing this probe cares about.
			if sh := strings.TrimPrefix(a, "-"); len(sh) == 1 && takesValue(flags.ShorthandLookup(sh)) {
				i++
			}
		}
	}
	return false
}

// renderError maps err to an exit code and writes it in the format the --json
// contract requires.
//
// UNDER --json THE ENVELOPE GOES TO STDOUT (#334), so `--json` means "stdout is
// always valid JSON" whatever the outcome. Before this, a single-entity failure
// left stdout EMPTY and put the envelope on stderr, so the obvious consumer —
//
//	json.loads(subprocess.run([...,'--json'], capture_output=True).stdout)
//
// died with "Expecting value: line 1 column 1", which reads like corrupt data
// or a parser bug rather than a server error. The diagnostic existed, in
// structured form, somewhere the caller was not looking. It also made the two
// `node get` forms disagree: the BATCHED one already keeps stdout valid JSON
// and reports failure through the exit code plus an `unavailable` array.
//
// Exit codes are untouched. They were already load-bearing and correct, and a
// caller should still branch on them first — the envelope tells you WHAT went
// wrong, the code tells you it went wrong at all.
//
// The one case that still goes to stderr is a command that has ALREADY written
// to stdout. Appending an envelope there would concatenate two JSON values and
// produce the unparseable stdout this change exists to remove, arrived at from
// the other end. Asked of the stream rather than assumed of the caller: see
// output.Wrote for the two paths that legitimately print and then fail.
// humanMessager is implemented by an error whose raw text is right for the
// --json envelope but unsafe to print on a terminal (cli#1131); the human
// branch asks it for the terminal-safe form.
type humanMessager interface{ HumanMessage() string }

func humanErrorText(err error) string {
	var h humanMessager
	if errors.As(err, &h) {
		return h.HumanMessage()
	}
	return err.Error()
}

func renderError(f *cmdutil.Factory, err error) int {
	err = withoutEchoedCommand(err)
	code := exitCodeFor(err)
	err = withStoredCredentialHint(f, code, err)
	err = withSessionCredentialHint(f, code, err)

	if !errors.Is(err, exitcode.ErrSilent) {
		message := err.Error()
		if text, ok := authoredRefusalText(err); ok {
			message = text
		}
		// #1131: --json is the machine contract and keeps the text as the server sent it,
		// where the encoder already makes it inert (it writes the C0 controls, an ESC among
		// them, as \u escapes). What the encoder leaves raw (C1 controls, bidi and other
		// format characters) is neutralised so the document can be printed safely (cli#2739).
		failure := map[string]any{"code": code, "message": output.SafeJSONText(message)}
		superseded, currentSession, currentStarted := api.SupersededSessionEvidence(err)
		if superseded && currentSession != "" {
			failure["sessionId"] = currentSession
			failure["startedAt"] = currentStarted
		}
		// cli#898: additive fields for an internal fault; `code` already means
		// the exit code, so the server's code is a new key.
		if fault, ok := api.InternalFaultOf(err); ok {
			failure["serverCode"] = fault.ServerCode
			if fault.RequestID != "" {
				failure["requestId"] = fault.RequestID
			}
		}
		// Scripts need the deliberate chat/lifecycle refusal's server code
		// alongside numeric exit 5. Keep this bounded to the named codes;
		// unrelated refusal envelopes retain their established shape.
		if code == exitcode.Conflict {
			for _, serverCode := range []string{"TEAM_CHAT_DUPLICATE", "TEAM_CHAT_POST_RATE_LIMITED", "TICKER_ON_SHORT_LIVED"} {
				if api.HasErrorCode(err, serverCode) {
					failure["serverCode"] = serverCode
					break
				}
			}
		}
		// cli#3072: the owner-limit and node-size refusals keep their server code beside the
		// exit (5 and 2), keyed on the code since they span exits like the ones below.
		for _, serverCode := range []string{"OWNER_LIMIT_REACHED", "NODE_CONTENT_TOO_LARGE"} {
			if api.HasErrorCode(err, serverCode) {
				failure["serverCode"] = serverCode
				break
			}
		}
		// cli#3749: a refusal about the task a write followed keeps the server's code.
		if claimCode := api.ClaimRefusalCode(err); claimCode != "" {
			failure["serverCode"] = claimCode
		}
		// #1327/#936: chat-search and team-tag refusals span exits, so they are keyed
		// on the code itself rather than the exit; a ledger replay conflict (#3071)
		// is told apart from other conflicts the same way.
		for _, serverCode := range []string{"TEAM_CHAT_SEARCH_QUERY_LENGTH", "TEAM_CHAT_SEARCH_CURSOR_INVALID", "TEAM_CHAT_SEARCH_ENCRYPTED", "TEAM_CHAT_TEAM_HEAD_INVALID", "TEAM_CHAT_TEAM_METADATA_FORBIDDEN", "IDEMPOTENCY_CONFLICT"} {
			if api.HasErrorCode(err, serverCode) {
				failure["serverCode"] = serverCode
				break
			}
		}
		// cli#3111: the fixed reason of a SESSION_NOT_LIVE refusal, additive beside
		// serverCode; absent when the server sent none or one outside the fixed set.
		// Another writer of "reason" follows (the batch distinct-assignees match,
		// cli#1567) and wins; the two are different commands' refusals and can
		// never be one error.
		if reason := api.SessionNotLiveReason(err); reason != "" {
			failure["reason"] = reason
		}
		var coded interface{ ServerCode() string }
		if errors.As(err, &coded) {
			failure["serverCode"] = coded.ServerCode()
		}
		// cli#3242: the class of an App memory whose slug is fixed, additive beside serverCode; absent unless it is one
		// of the two the server names.
		if class := api.SlugFixedMemoryClass(err); class != "" {
			failure["memoryClass"] = class
		}
		// Specific marker wins after every generic/fault/wrapper code writer,
		// regardless of envelope error order (Wolfgang ruling111707). On a
		// gateway fault only this marker wins: numeric exit, fault message and
		// requestId remain untouched; no successor pair or definitive hint.
		if api.HasErrorCode(err, "SESSION_SUPERSEDED") {
			failure["serverCode"] = "SESSION_SUPERSEDED"
		}
		// #1664: only PR_NOT_READY carries typed failing slots.
		var readiness interface{ PRReadinessSlots() []api.PRSlotFailure }
		if errors.As(err, &readiness) && readiness.PRReadinessSlots() != nil {
			failure["slots"] = readiness.PRReadinessSlots()
		}
		// cli#2738: a change a protected secret STAGED instead of applying.
		// The request id and the ceremony URL go in exactly as the server sent
		// them (the text neutralises them), because a script hands the URL to
		// the person who signs. `requestId` here is the change request's id, not
		// a server-fault request id: the two never occur together.
		var staged interface{ StagedSecretChange() (string, string) }
		if errors.As(err, &staged) {
			id, url := staged.StagedSecretChange()
			failure["requestId"] = output.ExactJSONString(id)
			failure["ceremonyUrl"] = output.ExactJSONString(url)
		}
		// cli#3936: an act (an API token, an account deletion, an OWNER grant) the server staged for a passkey
		// confirmation (a person with no live passkey is not asked for one to delete their own account, amalit-server#9724,
		// and from the CLI a server at 0.132.0 or later answers FRESH_SIGN_IN_REQUIRED for a deletion, cli#4489).
		// Same two keys and the same exactness; the two kinds never occur together.
		var stagedAct interface{ StagedActConfirmation() (string, string) }
		if errors.As(err, &stagedAct) {
			id, url := stagedAct.StagedActConfirmation()
			failure["requestId"] = output.ExactJSONString(id)
			failure["ceremonyUrl"] = output.ExactJSONString(url)
		}
		// cli#2758: a refused person reveal carries the server's own link to its passkey page
		// (SecretReadClient.revealUrl), byte for byte; absent for every other refusal.
		var reveal interface{ RevealURL() string }
		if errors.As(err, &reveal) {
			failure["revealUrl"] = output.ExactJSONString(reveal.RevealURL())
		}
		// cli#1565: a refused batch create names the failing task's 1-based
		// position; absent for every other refusal.
		var batch interface{ BatchPosition() int }
		if errors.As(err, &batch) {
			failure["position"] = batch.BatchPosition()
		}
		// cli#1567: a failed distinct-assignees match also names its reason.
		var matched interface{ BatchReason() string }
		if errors.As(err, &matched) && matched.BatchReason() != "" {
			failure["reason"] = matched.BatchReason()
		}
		// cli#4141: a caller that can never confirm names the server's reason (IMPERSONATION, RUN, WORKER_SESSION,
		// APP_KEY, or a later one), so a script can branch on it beside serverCode. Absent when none was sent. It is written AFTER the batch
		// reason above, which shares the key, so a typed confirmation refusal always wins the field (the two never
		// occur together; the order makes it explicit).
		var unavailable interface{ ConfirmationUnavailableReason() string }
		if errors.As(err, &unavailable) && unavailable.ConfirmationUnavailableReason() != "" {
			failure["reason"] = unavailable.ConfirmationUnavailableReason()
		}
		hasThreadWrapper := false
		details := api.CommentRecoveryDetails(err)
		if attestation := api.AuthoringAttestationDetails(err); attestation != nil {
			details = attestation
		}
		if details == nil {
			details = api.WorkerReportingDetails(err)
		}
		if details == nil {
			details = api.ResumeMismatchDetails(err)
		}
		if details == nil {
			details = api.DrivenElsewhereDetails(err)
		}
		if cloneDetails := api.CloneAgentDetails(err); cloneDetails != nil {
			details = cloneDetails
		}
		// cli#3072: the owner-limit and node-size refusals forward only the extensions
		// those codes define. Placed after the clone reader on purpose: an `agent clone`
		// refused at an owner's limit has the clone reader's details, which know none of
		// these keys, and this reader replaces them (nil for any other code).
		if limitDetails := api.OwnerLimitDetails(err); limitDetails != nil {
			details = limitDetails
		}
		// cli#3612: a finish refused for an unmet end condition names those conditions and
		// nothing else the server sent; absent for every other refusal.
		if endDetails := api.EndConditionDetails(err); endDetails != nil {
			details = endDetails
		}
		// cli#3197: a refused grant selection names the extensions the server sent
		// that the command chose to show; absent for every other refusal.
		var refused interface{ RefusalExtensions() map[string]any }
		if details == nil && errors.As(err, &refused) {
			details = refused.RefusalExtensions()
		}
		// A comment-add reply error names its intended thread, including when
		// the outcome is unknown, without changing the reply's own metadata.
		var threaded interface{ ThreadID() string }
		if errors.As(err, &threaded) {
			hasThreadWrapper = true
			if details == nil {
				details = map[string]any{}
				if serverCode := api.ServerCodeOf(err); serverCode != "" {
					details["code"] = serverCode
				}
			}
			details["threadId"] = threaded.ThreadID()
		}
		if details != nil {
			failure["extensions"] = details
		}
		// cli#2846: every server-derived STRING in the envelope gets the message's treatment, not
		// only the message. A valid id, a number and a null are unchanged (SafeJSONText only
		// replaces C1 controls and format characters), so an id copied into a later command still
		// round-trips.
		for k, v := range failure {
			failure[k] = neutraliseEnvelopeValue(v)
		}
		// A staged secret change's request id and ceremony URL are the one exception: they go in
		// exactly as the server sent them once decoded (cli#2738: a script hands the URL to the
		// person who signs), but with any C1 control or format character written as a \uXXXX
		// escape so the raw bytes cannot act on a terminal that shows the document.
		if errors.As(err, &staged) {
			id, url := staged.StagedSecretChange()
			failure["requestId"] = output.ExactJSONString(id)
			failure["ceremonyUrl"] = output.ExactJSONString(url)
		}
		if errors.As(err, &stagedAct) {
			id, url := stagedAct.StagedActConfirmation()
			failure["requestId"] = output.ExactJSONString(id)
			failure["ceremonyUrl"] = output.ExactJSONString(url)
		}
		// cli#2758 likewise: a person's passkey-page link (revealUrl) decodes to the server's exact
		// bytes (a pin of #2882), and goes on the wire as ExactJSONString too. The neutralising loop
		// above must not turn it into spaces.
		if errors.As(err, &reveal) {
			failure["revealUrl"] = output.ExactJSONString(reveal.RevealURL())
		}
		envelope := map[string]any{"error": failure}
		switch {
		case f.JSON && !f.IOStreams.Wrote():
			// If STDOUT ITSELF is broken — a full filesystem behind a
			// redirect, a closed pipe, a failing writer from an embedded
			// caller — the envelope has nowhere to land, and discarding that
			// second error would make the failure completely silent: a bare
			// exit code and not one word on either stream (PR #585 review,
			// @codex P2). Before this change the envelope went to stderr and
			// would have survived, so the fallback is what stops a routing
			// improvement from becoming a regression at the one moment the
			// caller most needs to be told something.
			if werr := output.WriteJSON(f.IOStreams.Out, envelope); werr != nil {
				_ = output.WriteJSON(f.IOStreams.ErrOut, envelope)
			}
		case f.JSON:
			// Payload already in flight; keep stdout a single valid document.
			_ = output.WriteJSON(f.IOStreams.ErrOut, envelope)
		default:
			message := humanErrorText(err) + api.CloneAgentDetailText(err)
			if superseded {
				if currentSession == "" {
					message = "Session superseded. No current-session details are available. No retry or rebind was attempted."
				} else {
					message = fmt.Sprintf("Session superseded. Current open session: %s (started %s). No retry or rebind was attempted.", output.SanitizeLine(currentSession), output.SanitizeLine(currentStarted))
				}
			}
			if text, ok := authoredRefusalText(err); ok {
				message = text
			}
			if reporting := api.WorkerReportingDetails(err); reporting != nil {
				message += fmt.Sprintf(" (server code: %v)", reporting["code"])
			}
			for _, key := range []string{"currentRevision", "threadId", "class"} {
				if value, ok := details[key]; ok && (key != "threadId" || !hasThreadWrapper || !strings.Contains(message, fmt.Sprint(value))) {
					// The detail comes from the server: control, format and
					// separator characters cannot reach the terminal or forge a line.
					message += fmt.Sprintf(" (%s: %s)", key, output.SafeLine(fmt.Sprint(value), 256))
				}
			}
			fmt.Fprintf(f.IOStreams.ErrOut, "amalit: %s\n", output.SafeError(message))
			// cli#1264: a clone refusal's blockers, one per line, after the answer.
			writeBlockerLines(f.IOStreams.ErrOut, api.CloneAgentBlockerLines(err))
		}
	}
	return code
}

// writeBlockerLines prints a clone refusal's blocker lines, one per line, indented. Each line
// goes through output.SafeError at this render site (cli#2857), like the message and the details
// above it: api.CloneAgentBlockerLines already neutralises each part (defense in depth), and the
// escape sequences and control characters it could miss become nothing or a space, never a
// dropped line or a blanked name (cor:dmo:050:18).
func writeBlockerLines(w io.Writer, lines []string) {
	for _, line := range lines {
		fmt.Fprintf(w, "  %s\n", output.SafeError(line))
	}
}

// storedCredentialHint is appended to an exit-3 failure when the refused key
// came from the token store (cli#875). It is deliberately generic: a 401 is not
// proof that a sign-in was cancelled (#1897 R66), so it never says why. The CLI
// does not retry and does not delete the stored token; re-login replaces it.
const storedCredentialHint = "your stored credential was refused; run `amalit auth login`"

// withStoredCredentialHint adds storedCredentialHint when the failure is
// AuthRequired, the message does not already name `amalit auth login` as its
// remedy, and every credential this invocation actually SENT was the stored
// user login (cli#1624). It reads the send-time record, never a second token
// lookup: AMALIT_TOKEN, an impersonation token (even one purged since), a host
// key or an explicit token gets no stored-login remedy, and neither does a
// failure before any request or after a mix of credentials, whose provenance
// is unknown.
func withStoredCredentialHint(f *cmdutil.Factory, code int, err error) error {
	if code != exitcode.AuthRequired || errors.Is(err, exitcode.ErrSilent) ||
		strings.Contains(err.Error(), "amalit auth login") {
		return err
	}
	if !f.Credentials().Only(api.CredentialStoredUser) {
		return err
	}
	// cli#2761: an already-redacted refusal carries a guard; the appended text is
	// output too, so the candidate in its final form must pass the same test.
	if api.OutputCarriesGuarded(err, err.Error()+" — "+storedCredentialHint) {
		return err
	}
	return fmt.Errorf("%w — %s", err, storedCredentialHint)
}

// withSessionCredentialHint adds the session credential's remedy to a refusal of a request that carried it (cli#4537): an
// ended or rotated credential and a person-only act are both the session's refusals, and the way out is the person's own
// token for that command or a new bind, never a quiet retry on the person's token. Only when every credential sent was the
// session's, like the stored-login hint.
func withSessionCredentialHint(f *cmdutil.Factory, code int, err error) error {
	if (code != exitcode.AuthRequired && code != exitcode.Forbidden) || errors.Is(err, exitcode.ErrSilent) ||
		strings.Contains(err.Error(), "--as-me") || strings.Contains(err.Error(), cmdutil.SessionCredentialHintPrefix) || !f.Credentials().Only(api.CredentialSession) {
		return err
	}
	hint := cmdutil.SessionCredentialHintFor(err.Error())
	if api.OutputCarriesGuarded(err, err.Error()+" — "+hint) {
		return err
	}
	return fmt.Errorf("%w — %s", err, hint)
}

// exitCodeFor is THE mapping from a command error to the process exit code, and
// it is extracted so a test can measure what a user actually gets
// (hadron-cli#533).
//
// The classification below is not reachable from `exitcode.FromError` alone:
// cobra's own refusals are plain errors carrying no exit code, so they read as
// the generic 1 until this runs. A command-level test calling
// `exitcode.FromError(root.Execute())` therefore measures a DIFFERENT value
// from the binary — and silently, since both are ints and the test's answer is
// only wrong for the errors cobra raises itself.
//
// That bit on #533: marking flags required moved three refusals from a
// hand-rolled `exitcode.Usage` to cobra's `required flag(s) … not set`. The
// user-visible exit code stayed 2 throughout, and three tests went red anyway,
// because they were asserting the pre-classification value.
func exitCodeFor(err error) int {
	code := exitcode.FromError(err)
	// Cobra reports unknown commands/arguments as plain errors;
	// classify them as usage errors so exit code 2 stays meaningful.
	if code == exitcode.Error && isUsageError(err) {
		return exitcode.Usage
	}
	return code
}

func isUsageError(err error) bool {
	msg := err.Error()
	return strings.HasPrefix(msg, "unknown command") ||
		strings.HasPrefix(msg, "unknown flag") ||
		strings.HasPrefix(msg, "accepts ") ||
		strings.HasPrefix(msg, "requires ") ||
		// cobra's MarkFlagRequired failure ("required flag(s) \"x\" not set") —
		// a missing required flag is a usage error, so it must exit 2 like the
		// other flag/arg validation failures, not the generic error code.
		strings.HasPrefix(msg, "required flag") ||
		// cobra's flag-group failures, same reasoning: MarkFlagsMutuallyExclusive
		// ("if any flags in the group …") and MarkFlagsOneRequired ("at least one
		// of the flags in the group …"). Both are the user combining flags
		// wrongly, and both were exiting 1 for every command that declares a
		// group (chat post/read, auth login, mcpserver update, …).
		strings.HasPrefix(msg, "if any flags in the group") ||
		strings.HasPrefix(msg, "at least one of the flags in the group")
}

// neutraliseEnvelopeValue applies output.SafeJSONText to every string inside a failure
// envelope value (cli#2846), whatever its Go type: a string, a *string, and any map, slice,
// array, struct or interface holding them (the typed PR slots, the clone-agent blockers and
// their subjects, a decoded server detail). Types are preserved, so a number, a boolean, a
// nil and the field order of a struct come out as they went in; only string contents change.
// A []byte is left as it is (it encodes as base64; the envelope holds no json.RawMessage).
func neutraliseEnvelopeValue(v any) any {
	if v == nil {
		return nil
	}
	out := neutraliseReflect(reflect.ValueOf(v), 0)
	return out.Interface()
}

// envelopeMaxDepth bounds the walk: a server detail is a shallow document, and a cyclic value
// must end in a refusal to descend, not a stack overflow (cli#2846 blind N4).
const envelopeMaxDepth = 32

func neutraliseReflect(v reflect.Value, depth int) reflect.Value {
	if depth > envelopeMaxDepth {
		return reflect.Zero(v.Type())
	}
	switch v.Kind() {
	case reflect.String:
		r := reflect.New(v.Type()).Elem()
		r.SetString(output.SafeJSONText(v.String()))
		return r
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		r := reflect.New(v.Type().Elem())
		r.Elem().Set(neutraliseReflect(v.Elem(), depth+1))
		return r
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		r := reflect.New(v.Type()).Elem()
		r.Set(neutraliseReflect(v.Elem(), depth+1))
		return r
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		r := reflect.MakeMapWithSize(v.Type(), v.Len())
		// A server-chosen key is a server string too. Two keys that differ only by characters
		// neutralised to the same text would collide, so visit them in sorted order and keep the
		// first, which makes the surviving value deterministic.
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i].Interface()) < fmt.Sprint(keys[j].Interface()) })
		for _, k := range keys {
			nk := neutraliseReflect(k, depth+1)
			if r.MapIndex(nk).IsValid() {
				continue
			}
			r.SetMapIndex(nk, neutraliseReflect(v.MapIndex(k), depth+1))
		}
		return r
	case reflect.Slice:
		if v.IsNil() || v.Type().Elem().Kind() == reflect.Uint8 {
			return v
		}
		r := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			r.Index(i).Set(neutraliseReflect(v.Index(i), depth+1))
		}
		return r
	case reflect.Array:
		r := reflect.New(v.Type()).Elem()
		for i := 0; i < v.Len(); i++ {
			r.Index(i).Set(neutraliseReflect(v.Index(i), depth+1))
		}
		return r
	case reflect.Struct:
		r := reflect.New(v.Type()).Elem()
		r.Set(v)
		for i := 0; i < v.NumField(); i++ {
			if r.Field(i).CanSet() {
				r.Field(i).Set(neutraliseReflect(v.Field(i), depth+1))
			}
		}
		return r
	}
	return v
}

// versionTemplate is the line -v and --version print: the same one
// `amalit version` prints (cli#4625). It is a literal, not a template over
// {{.Version}}, because the line carries the install marker too.
func versionTemplate(info build.Info) string {
	return "amalit " + info.Line() + "\n"
}
