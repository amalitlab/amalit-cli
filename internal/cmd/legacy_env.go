package cmd

import (
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// legacyEnvSuffixes are the variables a person sets for this CLI that were
// read as HADRON_<suffix> until v2.0.0 renamed the CLI hadron -> amalit
// (hadron-cli#4130) and are read only as AMALIT_<suffix> since. The rename is a
// hard cut, so an old name is never read; left alone it would be ignored
// without a word (a token that no longer signs you in, a server that is no
// longer the one you set). Variables the host poller sets in the agents it
// launches are not here: such an agent is relaunched by an amalit poller,
// which sets the new names.
var legacyEnvSuffixes = []string{
	"TOKEN",
	"SERVER",
	"ALLOW_HTTP",
	"SPEC_MEMORY",
	"CHAT_NODE",
	"CHAT_MEMORY",
	"CHAT_MESSAGES_LOC",
	"CHAT_HANDLE",
	"INTAKE_ADAPTER",
	"TEAM_GIT_DIR",
	"ALLOW_FOREIGN_BINDING",
	"HOST_KEY",
}

// legacyEnvExcluded are the old variables that are deliberately not guarded,
// each with the reason; the contract (agentic-usage.md) names them too, and a
// test fails when the two lists drift (#4143).
//
//	HADRON_PATH: not read by this CLI. It was the variable in the commands
//	`upgrade` prints (now AMALIT_PATH), set by the person who runs them, and the
//	printed commands fail loudly when it is unset.
var legacyEnvExcluded = []string{"PATH"}

// legacyEnvRefusal refuses to run while a HADRON_<suffix> above is set to a
// value and its AMALIT_<suffix> has none, naming the variables and never their
// values. An empty AMALIT_<suffix> counts as none: the readers treat it as
// unset, so a CI secret not yet defined would otherwise quiet the refusal and
// run signed out. With both set, the new name is the one read and the old one
// is left alone, so a shell can carry both while it moves.
func legacyEnvRefusal(lookup func(string) (string, bool)) error {
	var found []string
	for _, s := range legacyEnvSuffixes {
		if v, old := lookup("HADRON_" + s); !old || v == "" {
			continue
		}
		if v, cur := lookup("AMALIT_" + s); cur && v != "" {
			continue
		}
		found = append(found, s)
	}
	if len(found) == 0 {
		return nil
	}
	olds, news := make([]string, len(found)), make([]string, len(found))
	for i, s := range found {
		olds[i], news[i] = "HADRON_"+s, "AMALIT_"+s
	}
	subject, it := strings.Join(olds, ", ")+" are", "them"
	if len(found) == 1 {
		subject, it = olds[0]+" is", "it"
	}
	// A token in the environment is how a person keeps several accounts, so the
	// rename is right for them; someone who wants the browser login must unset it.
	hint := ""
	if slices.Contains(found, "TOKEN") {
		hint = " To sign in with `amalit auth login` instead, unset HADRON_TOKEN (AMALIT_TOKEN overrides a stored login)."
	}
	return exitcode.Newf(exitcode.Usage,
		"%s set, but this CLI is amalit since v2.0.0 and reads %s instead (hadron-cli#4130). Rename %s in your environment, then run the command again.%s Nothing was run",
		subject, strings.Join(news, ", "), it, hint)
}

// argsWantJSON reports whether --json is among args before a "--", for an
// error rendered before cobra has parsed the flags.
func argsWantJSON(args []string) bool {
	for _, a := range args {
		switch a {
		case "--":
			return false
		case "--json", "--json=true", "--json=1":
			return true
		}
	}
	return false
}

// readsSettings reports whether the invocation reads the person's settings, so
// that the old-variable refusal and the first-run copy apply to it. Help, the
// version, the contract and shell completion do not read them.
//
// The command is the first argument that is neither a flag nor a flag's value.
// A flag that takes a value is skipped together with that value, so
// `--server version memory ls` is `memory ls` and reads settings, and
// `--app -h memory ls` or `node create --name -h` is not a request for help.
// Which flags take a value is read from the command cobra itself resolves for
// the arguments: its own flags and the root's persistent ones, so a flag of a
// subcommand counts as well as --server. A flag cobra does not know is read as
// taking no value (#4143, #4158).
func readsSettings(root *cobra.Command, args []string) bool {
	leaf, _, err := root.Find(args)
	if err != nil || leaf == nil {
		leaf = root
	}
	locals, inherited := leaf.LocalFlags(), leaf.InheritedFlags()
	takesValue := func(name string, short bool) bool {
		if short {
			return flagTakesValue(locals.ShorthandLookup(name)) || flagTakesValue(inherited.ShorthandLookup(name))
		}
		return flagTakesValue(locals.Lookup(name)) || flagTakesValue(inherited.Lookup(name))
	}
	command := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return true
		case a == "--help" || a == "-h" || a == "--version":
			return false
		case strings.HasPrefix(a, "--"):
			if name, _, joined := strings.Cut(a[2:], "="); !joined && takesValue(name, false) {
				i++ // its value, whatever it spells
			}
		case strings.HasPrefix(a, "-") && len(a) > 1:
			// A group of shorthands (-abc): a letter that takes a value ends the
			// group, and the rest of the group is that value. Only when it is the
			// last letter is the value the next argument.
			for j := 1; j < len(a); j++ {
				if takesValue(a[j:j+1], true) {
					if j == len(a)-1 {
						i++
					}
					break
				}
			}
		case !command:
			switch a {
			case "version", "help", "completion", "agentic-usage", "__complete", "__completeNoDesc":
				return false
			}
			command = true
		}
	}
	return command
}

// flagTakesValue reports whether f is a flag that reads the argument after it.
func flagTakesValue(f *pflag.Flag) bool {
	return f != nil && f.NoOptDefVal == "" && f.Value.Type() != "bool"
}
