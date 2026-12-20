package cmd

import (
	"slices"
	"strings"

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
// version, the contract and shell completion do not read them. The command is
// the first argument that is not a flag; a flag's value in that place reads as a
// command, which fails safe: the checks run.
func readsSettings(args []string) bool {
	for _, a := range args {
		switch a {
		case "--":
			return true
		case "--help", "-h", "--version":
			return false
		}
	}
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		switch a {
		case "version", "help", "completion", "agentic-usage", "__complete", "__completeNoDesc":
			return false
		}
		return true
	}
	return false
}
