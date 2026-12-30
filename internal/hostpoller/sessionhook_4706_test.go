package hostpoller

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cli#4706: two IDENTICAL session-hook groups for one event run the hook twice, so --check must read them as not
// installed (as it does for two different ones, #4676) and --install must leave exactly one.

const exe4706 = "/opt/homebrew/bin/amalit"

// settings4706 writes a settings file holding, per event, the given number of identical groups of the hook for exe,
// and returns its path. extra is merged in as a top-level setting and a person's own Stop hook when true.
func settings4706(t *testing.T, root string, copies map[string]int, own bool) string {
	t.Helper()
	file := filepath.Join(root, claudeHookRel)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	hooks := map[string][]any{}
	for _, h := range sessionHooks(exe4706) {
		for i := 0; i < copies[h.event]; i++ {
			hooks[h.event] = append(hooks[h.event], map[string]any{"hooks": []any{h.entry()}})
		}
	}
	if own {
		hooks["Stop"] = append([]any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "echo mine"}}}}, hooks["Stop"]...)
	}
	cfg := map[string]any{"hooks": hooks, "model": "opus"}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// commands4706 is the commands the file holds for event, in order.
func commands4706(t *testing.T, file, event string) []string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, g := range cfg.Hooks[event] {
		for _, h := range g.Hooks {
			out = append(out, h.Command)
		}
	}
	return out
}

func TestIdenticalGroupsForOneEventAreNotInstalled4706(t *testing.T) {
	for _, ev := range []string{"SessionStart", "UserPromptSubmit", "Stop"} {
		t.Run(ev, func(t *testing.T) {
			root := t.TempDir()
			copies := map[string]int{"SessionStart": 1, "UserPromptSubmit": 1, "Stop": 1}
			if has, err := HasSessionHook(root, exe4706); err != nil || has {
				t.Fatalf("no file: has=%v err=%v", has, err)
			}
			settings4706(t, root, copies, false)
			if has, err := HasSessionHook(root, exe4706); err != nil || !has {
				t.Fatalf("one group per event is installed: has=%v err=%v", has, err)
			}
			copies[ev] = 2
			settings4706(t, root, copies, false)
			if has, err := HasSessionHook(root, exe4706); err != nil || has {
				t.Fatalf("two identical groups for %s must not read installed: has=%v err=%v", ev, has, err)
			}
		})
	}
}

func TestIdenticalGroupsOnAllThreeEventsAreNotInstalled4706(t *testing.T) {
	root := t.TempDir()
	settings4706(t, root, map[string]int{"SessionStart": 2, "UserPromptSubmit": 2, "Stop": 2}, false)
	if has, err := HasSessionHook(root, exe4706); err != nil || has {
		t.Fatalf("has=%v err=%v", has, err)
	}
	// Three copies read the same way.
	settings4706(t, root, map[string]int{"SessionStart": 3, "UserPromptSubmit": 3, "Stop": 3}, false)
	if has, err := HasSessionHook(root, exe4706); err != nil || has {
		t.Fatalf("three copies: has=%v err=%v", has, err)
	}
}

func TestInstallLeavesOneGroupPerEventAndThenChangesNothing4706(t *testing.T) {
	root := t.TempDir()
	file := settings4706(t, root, map[string]int{"SessionStart": 2, "UserPromptSubmit": 3, "Stop": 2}, true)
	wrote, err := InstallSessionHook(context.Background(), root, exe4706)
	if err != nil || !wrote {
		t.Fatalf("collapsing duplicates is a write: wrote=%v err=%v", wrote, err)
	}
	for _, h := range sessionHooks(exe4706) {
		n := 0
		for _, c := range commands4706(t, file, h.event) {
			if c == h.command {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s: %d copies of the hook after --install, want exactly 1", h.event, n)
		}
	}
	if has, err := HasSessionHook(root, exe4706); err != nil || !has {
		t.Fatalf("after --install the hook reads installed: has=%v err=%v", has, err)
	}
	before, _ := os.ReadFile(file)
	wrote, err = InstallSessionHook(context.Background(), root, exe4706)
	after, _ := os.ReadFile(file)
	if err != nil || wrote || string(before) != string(after) {
		t.Fatalf("a second --install changes nothing: wrote=%v err=%v", wrote, err)
	}
}

// A person's own hooks and settings stay as they are while the duplicates collapse.
func TestCollapsingDuplicatesKeepsAPersonsOwnHooksAndSettings4706(t *testing.T) {
	root := t.TempDir()
	file := settings4706(t, root, map[string]int{"SessionStart": 2, "UserPromptSubmit": 2, "Stop": 2}, true)
	if _, err := InstallSessionHook(context.Background(), root, exe4706); err != nil {
		t.Fatal(err)
	}
	stop := commands4706(t, file, "Stop")
	if len(stop) != 2 || stop[0] != "echo mine" {
		t.Fatalf("the person's own Stop hook stays, first: %q", stop)
	}
	b, _ := os.ReadFile(file)
	if !strings.Contains(string(b), `"model": "opus"`) {
		t.Fatalf("a setting of the person's was lost: %s", b)
	}
}

// The case #4676/#4701 pins: an old path and the current one still read not installed, and --install leaves one.
func TestAnOldPathBesideTheCurrentOneStillCollapses4706(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, claudeHookRel)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	const old = "/cellar/amalit/2.0.0/bin/amalit"
	hooks := map[string][]any{}
	for _, e := range []string{old, exe4706} {
		for _, h := range sessionHooks(e) {
			hooks[h.event] = append(hooks[h.event], map[string]any{"hooks": []any{h.entry()}})
		}
	}
	b, _ := json.Marshal(map[string]any{"hooks": hooks})
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if has, err := HasSessionHook(root, exe4706); err != nil || has {
		t.Fatalf("has=%v err=%v", has, err)
	}
	if _, err := InstallSessionHook(context.Background(), root, exe4706); err != nil {
		t.Fatal(err)
	}
	for _, h := range sessionHooks(exe4706) {
		if got := commands4706(t, file, h.event); len(got) != 1 || got[0] != h.command {
			t.Errorf("%s: %q", h.event, got)
		}
	}
}

// The first copy stays and a person's hook between two copies keeps its place: [ours, mine, ours] becomes [ours, mine].
func TestTheFirstCopyStaysWhereItWas4706(t *testing.T) {
	root := t.TempDir()
	file := settings4706(t, root, map[string]int{"SessionStart": 1, "UserPromptSubmit": 1, "Stop": 2}, false)
	b, _ := os.ReadFile(file)
	var cfg map[string]any
	_ = json.Unmarshal(b, &cfg)
	stop := cfg["hooks"].(map[string]any)["Stop"].([]any)
	mine := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "echo mine"}}}
	cfg["hooks"].(map[string]any)["Stop"] = []any{stop[0], mine, stop[1]}
	b, _ = json.Marshal(cfg)
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSessionHook(context.Background(), root, exe4706); err != nil {
		t.Fatal(err)
	}
	got := commands4706(t, file, "Stop")
	want := sessionHooks(exe4706)[2].command
	if len(got) != 2 || got[0] != want || got[1] != "echo mine" {
		t.Fatalf("Stop after --install = %q, want [ours, echo mine]", got)
	}
}

// BLIND P2 / LOCAL P3 on #4728: a copy is dropped only for a group of the same shape. SessionStart
// [{matcher:startup, ours}, {ours}] runs the hook on startup AND on resume and clear; keeping only the startup group would
// stop it running on the others, so both stay (as before cli#4706). Two startup-only groups are identical and collapse.
func TestACopyInAGroupOfAnotherShapeIsKept4706(t *testing.T) {
	for name, c := range map[string]struct {
		groups   func(entry map[string]any) []any
		wantLen  int
		wantRead bool // read installed after --install
	}{
		"matcher group then plain group": {func(e map[string]any) []any {
			return []any{map[string]any{"matcher": "startup", "hooks": []any{e}}, map[string]any{"hooks": []any{e}}}
		}, 2, true},
		"plain group then matcher group": {func(e map[string]any) []any {
			return []any{map[string]any{"hooks": []any{e}}, map[string]any{"matcher": "startup", "hooks": []any{e}}}
		}, 2, true},
		"two groups with the same matcher": {func(e map[string]any) []any {
			return []any{map[string]any{"matcher": "startup", "hooks": []any{e}}, map[string]any{"matcher": "startup", "hooks": []any{e}}}
		}, 1, true},
		// BLIND and LOCAL P2 on #4728 (second head): each shape keeps its own first copy.
		"startup, plain, plain":          {func(e map[string]any) []any { return mixed4706(e, "m", "", "") }, 2, true},
		"plain, startup, startup":        {func(e map[string]any) []any { return mixed4706(e, "", "m", "m") }, 2, true},
		"plain, startup, plain":          {func(e map[string]any) []any { return mixed4706(e, "", "m", "") }, 2, true},
		"startup, startup, plain, plain": {func(e map[string]any) []any { return mixed4706(e, "m", "m", "", "") }, 2, true},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			file := settings4706(t, root, map[string]int{"SessionStart": 1, "UserPromptSubmit": 1, "Stop": 1}, false)
			b, _ := os.ReadFile(file)
			var cfg map[string]any
			_ = json.Unmarshal(b, &cfg)
			hooks := cfg["hooks"].(map[string]any)
			entry := hooks["SessionStart"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
			hooks["SessionStart"] = c.groups(entry)
			b, _ = json.Marshal(cfg)
			if err := os.WriteFile(file, b, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := InstallSessionHook(context.Background(), root, exe4706); err != nil {
				t.Fatal(err)
			}
			if got := commands4706(t, file, "SessionStart"); len(got) != c.wantLen {
				t.Fatalf("SessionStart copies after --install = %d, want %d", len(got), c.wantLen)
			}
			if has, err := HasSessionHook(root, exe4706); err != nil || has != c.wantRead {
				t.Fatalf("has=%v err=%v", has, err)
			}
		})
	}
}

// mixed4706 is one group per matcher given: "" for a plain group, else a group scoped to that matcher.
func mixed4706(e map[string]any, matchers ...string) []any {
	var out []any
	for _, m := range matchers {
		g := map[string]any{"hooks": []any{e}}
		if m != "" {
			g["matcher"] = m
		}
		out = append(out, g)
	}
	return out
}
