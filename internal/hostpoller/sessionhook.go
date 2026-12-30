package hostpoller

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// The reset session hook (cli#4578 part 1): Claude Code runs `amalit team session hook` on three of its events, and
// the command stamps the pending reset's record. It shares the model-report hook's files and its add-only installer.
//
// `|| exit 0` and the output discard are not decoration. Exit code 2 from a UserPromptSubmit hook BLOCKS the prompt and
// from a Stop hook keeps the agent going, and 2 is this CLI's usage error: an older release on PATH answers a command it
// does not know with exactly that. So the two events that must never be held print nothing and always exit 0 in the shell
// line itself. SessionStart is the one whose output is wanted (it joins the fresh context), so it keeps what the command
// prints, but only when the command succeeded, so an old release's usage text can never become context. The hook is pinned
// by a test and must not change between releases: a changed definition is a second hook beside the first.

// sessionHookTimeout is the hook's own bound, in seconds. The command keeps itself under a second.
const sessionHookTimeout = 5

// shQuote is s as one single-quoted shell word.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// sessionHooks is every event the reset's hook is installed for. exe is the path of the running binary (cli#4578 gate:
// the hook runs THIS binary by its full path, never whatever `amalit` a PATH names later), shell-quoted.
func sessionHooks(exe string) []toolHook {
	cmd := shQuote(exe) + " team session hook"
	silent := cmd + " >/dev/null 2>&1 || exit 0"
	start := `out=$(` + cmd + ` 2>/dev/null) || exit 0; [ -z "$out" ] || printf '%s\n' "$out"; exit 0`
	return []toolHook{
		{event: "SessionStart", command: start, timeout: sessionHookTimeout},
		{event: "UserPromptSubmit", command: silent, timeout: sessionHookTimeout},
		{event: "Stop", command: silent, timeout: sessionHookTimeout},
	}
}

// SessionHookFile is the config file the reset hook goes in, under the worktree root.
func SessionHookFile(root string) string {
	f, _ := PIIHookFile("claude", root)
	return f
}

// InstallSessionHook adds the reset hook's three events to the worktree's .claude/settings.local.json. wrote is false
// when all three were already there. It only adds: other hooks and settings stay.
func InstallSessionHook(ctx context.Context, root, exe string, accept ...string) (wrote bool, err error) {
	t, err := piiHookTarget("claude", root)
	if err != nil {
		return false, err
	}
	if !filepath.IsAbs(exe) {
		return false, errors.New("the hook runs the binary by its full path, and this one has none")
	}
	for _, h := range sessionHooks(exe) {
		w, err := installToolHook(ctx, t, h)
		if err != nil {
			return wrote, err
		}
		wrote = wrote || w
	}
	return wrote, nil
}

// HasSessionHook reports whether the worktree's settings file has all three events. A missing file has none.
func HasSessionHook(root string, exes ...string) (bool, error) {
	exe := exes[0]
	t, err := piiHookTarget("claude", root)
	if err != nil {
		return false, err
	}
	if _, serr := os.Stat(root); serr != nil {
		return false, serr
	}
	for _, h := range sessionHooks(exe) {
		has, err := fileHasToolHook(t, h)
		if err != nil || !has {
			return false, err
		}
	}
	return true, nil
}
