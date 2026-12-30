package hostpoller

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
		{event: "SessionStart", command: start, timeout: sessionHookTimeout, replaces: ownSessionHook("SessionStart")},
		{event: "UserPromptSubmit", command: silent, timeout: sessionHookTimeout, replaces: ownSessionHook("UserPromptSubmit")},
		{event: "Stop", command: silent, timeout: sessionHookTimeout, replaces: ownSessionHook("Stop")},
	}
}

// quotedExe finds the shell-quoted binary path a session-hook command runs.
var quotedExe = regexp.MustCompile(`'((?:[^']|'\\'')*)' team session hook`)

// ownSessionHook says whether a command is exactly what sessionHooks would have installed for event with SOME binary
// path: the hook of an earlier release, or one baked with a path since gone. Only that: a person's own command that
// merely mentions the subcommand is never matched, because the command must equal the one regenerated from its path.
func ownSessionHook(event string) func(string) bool {
	return func(command string) bool {
		m := quotedExe.FindStringSubmatch(command)
		if m == nil {
			return false
		}
		exe := strings.ReplaceAll(m[1], `'\''`, `'`)
		for _, h := range sessionHooks(exe) {
			if h.event == event {
				return h.command == command
			}
		}
		return false
	}
}

// SessionHookFile is the config file the reset hook goes in, under the worktree root.
func SessionHookFile(root string) string {
	f, _ := PIIHookFile("claude", root)
	return f
}

// InstallSessionHook adds the reset hook's three events to the worktree's .claude/settings.local.json. The hook is
// baked with ONE path, chosen by what the paths resolve to (cli#4601): exe when it is a stable link, else a stable-link
// hook already in the file that names this same binary (a run by the resolved path does not downgrade it), else exe.
// Every other session hook of this CLI (an earlier release's path, a second hook beside the first) is replaced, so the
// file holds one hook per event, never two, and a hook baked with the resolved path migrates to the link as soon as
// the link is what runs. wrote is false when the file already was exactly that. accept names further paths known to be
// this same binary (not on disk, say). Other hooks and settings stay.
func InstallSessionHook(ctx context.Context, root, exe string, accept ...string) (wrote bool, err error) {
	t, err := piiHookTarget("claude", root)
	if err != nil {
		return false, err
	}
	if !filepath.IsAbs(exe) {
		return false, errors.New("the hook runs the binary by its full path, and this one has none")
	}
	keep := exe
	if !isLinkPath(exe) {
		for _, p := range ownHookExes(t) {
			if p != exe && isLinkPath(p) && sameBinary(p, exe, accept) {
				keep = p
				break
			}
		}
	}
	for _, h := range sessionHooks(keep) {
		w, err := installToolHook(ctx, t, h)
		if err != nil {
			return wrote, err
		}
		wrote = wrote || w
	}
	return wrote, nil
}

// sameBinary says whether p names the same binary as exe: the same path, one of the paths known to be it, or a path
// that resolves to the same file.
func sameBinary(p, exe string, accept []string) bool {
	if p == exe || slices.Contains(accept, p) {
		return true
	}
	a, err1 := filepath.EvalSymlinks(p)
	b, err2 := filepath.EvalSymlinks(exe)
	return err1 == nil && err2 == nil && a == b
}

// isLinkPath says whether p is a link to somewhere else (a stable link, not a resolved target).
func isLinkPath(p string) bool {
	r, err := filepath.EvalSymlinks(p)
	return err == nil && r != p
}

// ownHookExes is the binary path of every session hook of this CLI the worktree's file holds, in file order.
func ownHookExes(t modelHookTarget) []string {
	root, err := os.OpenRoot(t.root)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	raw, _, exists, err := readHookConfig(root, t.rel)
	if err != nil || !exists {
		return nil
	}
	var cfg struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return nil
	}
	var out []string
	for _, h := range sessionHooks("/x") {
		for _, g := range cfg.Hooks[h.event] {
			for _, e := range g.Hooks {
				if m := quotedExe.FindStringSubmatch(e.Command); m != nil && ownSessionHook(h.event)(e.Command) {
					out = append(out, strings.ReplaceAll(m[1], `'\''`, `'`))
				}
			}
		}
	}
	return out
}

// HasSessionHook reports whether the worktree's settings file has all three events for ONE of exes (the path the running
// binary bakes in now, and the forms an earlier release baked in). A missing file has none.
func HasSessionHook(root string, exes ...string) (bool, error) {
	t, err := piiHookTarget("claude", root)
	if err != nil {
		return false, err
	}
	if _, serr := os.Stat(root); serr != nil {
		return false, serr
	}
	// A hook naming another path of the SAME binary (its stable link when this run is by the resolved target, or the
	// reverse) is the hook installed: judge it by what its path resolves to, not by the name it was run by.
	for _, p := range ownHookExes(t) {
		for _, e := range exes {
			if sameBinary(p, e, nil) {
				exes = append(exes, p)
				break
			}
		}
	}
	for _, exe := range exes {
		all := true
		for _, h := range sessionHooks(exe) {
			has, err := fileHasToolHook(t, h)
			if err != nil {
				return false, err
			}
			if !has {
				all = false
				break
			}
		}
		if all {
			return true, nil
		}
	}
	return false, nil
}
