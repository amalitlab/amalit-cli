package cmdutil

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// activeMemoryNote is the one stderr line a command prints when it used the saved active memory
// (`amalit memory set-active`) because -m was not given. It is never written to stdout, so --json
// stays byte-identical with and without the default (cli#1236).
func activeMemoryNote(memory string) string {
	return "note: using active memory " + memory + " (amalit memory set-active)"
}

// activeMemory returns the saved active memory, or "" when none is set or the config cannot be read
// (a command that needs the config for anything else reports that on its own path; here a failure
// only means no default, which is today's behaviour).
func activeMemory(f *Factory) string {
	// A factory with no config source (a command wired without one) has no saved memory.
	if f == nil || (f.cfg == nil && f.ConfigFn == nil) {
		return ""
	}
	cfg, err := f.Config()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(cfg.Memory())
}

// MemoryOrActive is the memory a command should use for a bare loc or a write: the -m value when one
// was given, else the saved active memory, else "" (the command then meets the refusal it always
// had). Precedence is therefore -m, then `memory set-active`, then today's behaviour.
//
// refs are the node refs the command will compose against the memory. When there are some and none of
// them composes (a node id, a qualified URN and an event code name their own node), the default is not
// used and no note is printed: a fully qualified ref is never overridden (cli#1236). A command with no
// refs (a write target, a required scope) passes none and gets the default whenever -m is absent.
//
// An -m that was passed but empty (-m "") is the caller's to refuse, not a request for the default.
// The note goes to stderr, once per call; a command calls this once.
func MemoryOrActive(f *Factory, cmd *cobra.Command, memory string, refs ...string) string {
	if strings.TrimSpace(memory) != "" || (cmd != nil && cmd.Flags().Changed("memory")) {
		return memory
	}
	if len(refs) > 0 && !anyComposes(refs) {
		return memory
	}
	active := activeMemory(f)
	if active == "" {
		return memory
	}
	fmt.Fprintln(f.IOStreams.ErrOut, activeMemoryNote(active))
	return active
}

// MemoriesOrActive is MemoryOrActive for a repeatable -m (node replace, asset list): when none was
// given, the saved active memory is the one memory used.
func MemoriesOrActive(f *Factory, cmd *cobra.Command, memories []string) []string {
	for _, m := range memories {
		if strings.TrimSpace(m) != "" {
			return memories
		}
	}
	if cmd != nil && cmd.Flags().Changed("memory") {
		return memories
	}
	active := activeMemory(f)
	if active == "" {
		return memories
	}
	fmt.Fprintln(f.IOStreams.ErrOut, activeMemoryNote(active))
	return []string{active}
}

// InMemory names the memory a destructive command resolved to, for its confirmation prompt: what
// followed by " in memory <memory>" when the ref composes with a memory (a bare loc), and what alone
// when the ref names its own memory (a qualified URN already says which). The prompt and the
// request are built from the same resolved value, so the memory a person agrees to is the one the
// request lands in (cli#1236, R1).
func InMemory(what, memory string, refs ...string) string {
	memory = strings.TrimSpace(memory)
	if memory == "" || (len(refs) > 0 && !anyComposes(refs)) {
		return what
	}
	return what + " in memory " + memory
}

func anyComposes(refs []string) bool {
	for _, r := range refs {
		if ComposesWithMemory(r) {
			return true
		}
	}
	return false
}

// RequiredMemory is MemoryOrActive for a command whose -m is its one required target (a write's home or
// the scope of a read): -m, else the saved active memory, else the refusal the command always gave. The
// refusal keeps cobra's own wording for a missing required flag, so a script that matched it still does.
func RequiredMemory(f *Factory, cmd *cobra.Command, memory string) (string, error) {
	memory = MemoryOrActive(f, cmd, memory)
	if strings.TrimSpace(memory) == "" {
		return "", exitcode.Newf(exitcode.Usage, `required flag(s) "memory" not set`)
	}
	return memory, nil
}
