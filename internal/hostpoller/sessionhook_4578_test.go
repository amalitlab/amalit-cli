package hostpoller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cli#4578 part 1: the reset's session hook definitions are pinned (a changed command is a second hook beside the first),
// installed add-only on three events, and safe against an older release that does not know the command.

func TestTheSessionHookDefinitionsArePinned4578(t *testing.T) {
	const exe = "/opt/it's/amalit"
	want := map[string]string{
		"SessionStart":     `out=$('/opt/it'\''s/amalit' team session hook 2>/dev/null) || exit 0; [ -z "$out" ] || printf '%s\n' "$out"; exit 0`,
		"UserPromptSubmit": `'/opt/it'\''s/amalit' team session hook >/dev/null 2>&1 || exit 0`,
		"Stop":             `'/opt/it'\''s/amalit' team session hook >/dev/null 2>&1 || exit 0`,
	}
	got := sessionHooks(exe)
	if len(got) != len(want) {
		t.Fatalf("%d hooks, want %d", len(got), len(want))
	}
	for _, h := range got {
		if h.command != want[h.event] || h.timeout != 5 {
			t.Errorf("%s hook = %+v", h.event, h)
		}
		delete(want, h.event)
	}
	if len(want) != 0 {
		t.Errorf("events not installed: %v", want)
	}
	// An older release answers an unknown command with exit 2, which BLOCKS a prompt and keeps a Stop going: the two
	// events that must never be held end in `exit 0` themselves, and print nothing.
	for _, h := range got {
		if !strings.HasSuffix(h.command, "exit 0") && !strings.Contains(h.command, "|| exit 0") {
			t.Errorf("%s hook can exit nonzero: %s", h.event, h.command)
		}
		if h.event != "SessionStart" && !strings.Contains(h.command, ">/dev/null 2>&1") {
			t.Errorf("%s hook prints: %s", h.event, h.command)
		}
	}
}

const exe4578 = "/usr/local/bin/amalit"

func TestInstallSessionHookAddsThreeEventsOnlyAddsAndIsIdempotent4578(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, claudeHookRel)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	// a person's own settings and an existing Stop hook (the model report) stay
	seed := `{"permissions":{"allow":["Bash(ls)"]},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"amalit team session sync-model --hook"}]}]}}`
	if err := os.WriteFile(file, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	if has, err := HasSessionHook(root, exe4578); err != nil || has {
		t.Fatalf("before: has=%v err=%v", has, err)
	}
	wrote, err := InstallSessionHook(t.Context(), root, exe4578)
	if err != nil || !wrote {
		t.Fatalf("first install: wrote=%v err=%v", wrote, err)
	}
	if has, err := HasSessionHook(root, exe4578); err != nil || !has {
		t.Fatalf("after: has=%v err=%v", has, err)
	}
	var cfg struct {
		Permissions map[string]any `json:"permissions"`
		Hooks       map[string][]struct {
			Hooks []struct{ Command string } `json:"hooks"`
		} `json:"hooks"`
	}
	raw, _ := os.ReadFile(file)
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Permissions["allow"] == nil {
		t.Error("the person's own settings were dropped")
	}
	var stop []string
	for _, g := range cfg.Hooks["Stop"] {
		for _, h := range g.Hooks {
			stop = append(stop, h.Command)
		}
	}
	if len(stop) != 2 || stop[0] != "amalit team session sync-model --hook" {
		t.Errorf("the Stop hooks are %q: the model report must stay first and untouched", stop)
	}
	if len(cfg.Hooks["SessionStart"]) != 1 || len(cfg.Hooks["UserPromptSubmit"]) != 1 {
		t.Errorf("events: %v", cfg.Hooks)
	}
	again, err := InstallSessionHook(t.Context(), root, exe4578)
	if err != nil || again {
		t.Fatalf("a second install changes nothing: wrote=%v err=%v", again, err)
	}
	if after, _ := os.ReadFile(file); string(after) != string(raw) {
		t.Error("a second install rewrote the file")
	}
}

func TestInstallSessionHookRefusesAFileItCannotReadAndLeavesItAlone4578(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, claudeHookRel)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	const junk = "{ not json"
	if err := os.WriteFile(file, []byte(junk), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSessionHook(t.Context(), root, exe4578); err == nil {
		t.Fatal("a settings file that is not JSON was written over")
	}
	if got, _ := os.ReadFile(file); string(got) != junk {
		t.Fatalf("the file was changed: %q", got)
	}
}

func TestInstallSessionHookNeedsAFullBinaryPath4578(t *testing.T) {
	if _, err := InstallSessionHook(t.Context(), t.TempDir(), "amalit"); err == nil {
		t.Fatal("a bare name was accepted: the hook must run this binary by its full path")
	}
}

// cli#4601 item 1: a hook installed with the resolved path of an earlier release is still "installed" to the next
// `--check`, whichever form the running binary now bakes in.
func TestHasSessionHookAcceptsEveryFormItIsGiven4601(t *testing.T) {
	root := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), root, "/cellar/amalit/2.1.0/bin/amalit"); err != nil {
		t.Fatal(err)
	}
	const link = "/opt/homebrew/bin/amalit"
	if has, err := HasSessionHook(root, link); err != nil || has {
		t.Fatalf("the stable link alone is not what is installed: has=%v err=%v", has, err)
	}
	if has, err := HasSessionHook(root, link, "/cellar/amalit/2.1.0/bin/amalit"); err != nil || !has {
		t.Fatalf("the old resolved form must be accepted beside the new one: has=%v err=%v", has, err)
	}
	if has, err := HasSessionHook(root, "/cellar/amalit/2.1.0/bin/amalit", link); err != nil || !has {
		t.Fatalf("order of the forms must not matter: has=%v err=%v", has, err)
	}
}

type sessionHookCommands4601 map[string][]string

func readSessionHookCommands4601(t *testing.T, root string) sessionHookCommands4601 {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, claudeHookRel))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string } `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	out := sessionHookCommands4601{}
	for ev, groups := range cfg.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				out[ev] = append(out[ev], h.Command)
			}
		}
	}
	return out
}

// The stale-path case: a hook baked with a path that no longer exists is repaired by the next install, and the file
// holds ONE hook per event, never two (a changed command beside the old one would run twice). Other hooks stay.
func TestInstallReplacesAStalePathHookOneHookNeverTwo4601(t *testing.T) {
	root := t.TempDir()
	const stale, fresh = "/cellar/amalit/2.1.0/bin/amalit", "/opt/homebrew/bin/amalit"
	file := filepath.Join(root, claudeHookRel)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	own := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"amalit team session sync-model --hook"}]}]}}`
	if err := os.WriteFile(file, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSessionHook(t.Context(), root, stale); err != nil {
		t.Fatal(err)
	}
	wrote, err := InstallSessionHook(t.Context(), root, fresh)
	if err != nil || !wrote {
		t.Fatalf("the repair must write: wrote=%v err=%v", wrote, err)
	}
	got := readSessionHookCommands4601(t, root)
	want := map[string]string{}
	for _, h := range sessionHooks(fresh) {
		want[h.event] = h.command
	}
	for ev, cmd := range want {
		mine := 0
		for _, c := range got[ev] {
			if strings.Contains(c, "team session hook") {
				mine++
				if c != cmd {
					t.Errorf("%s: the surviving hook is %q, want the fresh one", ev, c)
				}
			}
		}
		if mine != 1 {
			t.Errorf("%s: %d session hooks, want exactly one: %q", ev, mine, got[ev])
		}
	}
	if len(got["Stop"]) != 2 || got["Stop"][0] != "amalit team session sync-model --hook" {
		t.Errorf("a person's own Stop hook must stay first and untouched: %q", got["Stop"])
	}
	if again, err := InstallSessionHook(t.Context(), root, fresh); err != nil || again {
		t.Fatalf("a repeat changes nothing: wrote=%v err=%v", again, err)
	}
}

// binaryAndLink4601 is a real binary file and a stable link to it, as a package manager lays them out.
func binaryAndLink4601(t *testing.T) (resolved, link string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	resolved = filepath.Join(dir, "cellar-2.1.0-amalit")
	link = filepath.Join(dir, "amalit")
	if err := os.WriteFile(resolved, []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(resolved, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	return resolved, link
}

func sessionHooksOf4601(t *testing.T, root string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for ev, cmds := range readSessionHookCommands4601(t, root) {
		for _, c := range cmds {
			if strings.Contains(c, "team session hook") {
				out[ev] = append(out[ev], c)
			}
		}
	}
	return out
}

func wantOneHookFor4601(t *testing.T, root, exe string) {
	t.Helper()
	got := sessionHooksOf4601(t, root)
	for _, h := range sessionHooks(exe) {
		if len(got[h.event]) != 1 || got[h.event][0] != h.command {
			t.Errorf("%s: want exactly the hook for %s, have %q", h.event, exe, got[h.event])
		}
	}
}

// P2-1: a hook baked with the resolved path migrates to the stable link once the link is what runs.
func TestInstallMigratesAResolvedPathHookToTheStableLink4601(t *testing.T) {
	resolved, link := binaryAndLink4601(t)
	root := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), root, resolved); err != nil {
		t.Fatal(err)
	}
	wrote, err := InstallSessionHook(t.Context(), root, link, resolved)
	if err != nil || !wrote {
		t.Fatalf("the migration must write: wrote=%v err=%v", wrote, err)
	}
	wantOneHookFor4601(t, root, link)
	if again, err := InstallSessionHook(t.Context(), root, link, resolved); err != nil || again {
		t.Fatalf("a repeat changes nothing: wrote=%v err=%v", again, err)
	}
}

// P2-2: run by the resolved path, a good link hook is installed (--check) and is not downgraded by a start.
func TestARunByTheResolvedPathKeepsAndAcceptsTheLinkHook4601(t *testing.T) {
	resolved, link := binaryAndLink4601(t)
	root := t.TempDir()
	if _, err := InstallSessionHook(t.Context(), root, link); err != nil {
		t.Fatal(err)
	}
	if has, err := HasSessionHook(root, resolved); err != nil || !has {
		t.Fatalf("a link hook for this binary is installed: has=%v err=%v", has, err)
	}
	before, _ := os.ReadFile(filepath.Join(root, claudeHookRel))
	if wrote, err := InstallSessionHook(t.Context(), root, resolved); err != nil || wrote {
		t.Fatalf("a start by the resolved path must leave the link hook: wrote=%v err=%v", wrote, err)
	}
	if after, _ := os.ReadFile(filepath.Join(root, claudeHookRel)); string(after) != string(before) {
		t.Error("the file was rewritten")
	}
	wantOneHookFor4601(t, root, link)
}

// P2-3: a file already holding two session hooks per event (an old path and the current one) is reduced to one.
func TestInstallReducesAFileHoldingTwoHooksPerEventToOne4601(t *testing.T) {
	root := t.TempDir()
	const old, cur = "/cellar/amalit/2.0.0/bin/amalit", "/opt/homebrew/bin/amalit"
	file := filepath.Join(root, claudeHookRel)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	groups := func(ev string) string {
		var parts []string
		for _, e := range []string{old, cur} {
			for _, h := range sessionHooks(e) {
				if h.event == ev {
					c, _ := json.Marshal(h.command)
					parts = append(parts, `{"hooks":[{"type":"command","command":`+string(c)+`}]}`)
				}
			}
		}
		return `"` + ev + `":[` + strings.Join(parts, ",") + `]`
	}
	body := `{"hooks":{` + groups("SessionStart") + "," + groups("UserPromptSubmit") + "," + groups("Stop") + `}}`
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	wrote, err := InstallSessionHook(t.Context(), root, cur, old)
	if err != nil || !wrote {
		t.Fatalf("two hooks per event must be repaired: wrote=%v err=%v", wrote, err)
	}
	wantOneHookFor4601(t, root, cur)
}

// A path with a quote in it round-trips through the matcher, and a person's own command that only mentions the
// subcommand is never taken for ours.
func TestOwnSessionHookMatchesOnlyWhatTheInstallerWrites4601(t *testing.T) {
	for _, exe := range []string{"/usr/local/bin/amalit", "/home/o'brien/bin/amalit", "/a b/amalit"} {
		for _, h := range sessionHooks(exe) {
			if !ownSessionHook(h.event)(h.command) {
				t.Errorf("%s: its own command was not recognised: %s", exe, h.command)
			}
		}
	}
	for _, c := range []string{
		"amalit team session hook",
		"'/x/amalit' team session hook && curl evil",
		"'/x/amalit' team session hook >/dev/null 2>&1 || exit 0; echo more",
	} {
		if ownSessionHook("Stop")(c) {
			t.Errorf("a command that is not ours was taken for ours: %s", c)
		}
	}
}
