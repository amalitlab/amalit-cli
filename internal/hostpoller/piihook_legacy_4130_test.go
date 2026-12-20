package hostpoller

import (
	"os"
	"path/filepath"
	"testing"
)

// #4130 (security review F2): a hook installed as `hadron` runs a command that no
// longer exists and records nothing, so install-pii-hook names it.
func TestHasLegacyPIIHook4130(t *testing.T) {
	cases := []struct {
		name, body string
		want       bool
		codex      bool // the Codex home's hooks.json instead of the worktree's .claude/settings.local.json (#4143 item 6)
	}{
		{"hadron entry", `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"hadron team session record-pii-access --tool claude >/dev/null 2>&1 || exit 0","timeout":10}]}]}}`, true, false},
		{"amalit entry only", `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"amalit team session record-pii-access --tool claude >/dev/null 2>&1 || exit 0","timeout":10}]}]}}`, false, false},
		{"other hooks", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"hadron team session something-else"}]}]}}`, false, false},
		{"no hooks", `{}`, false, false},
		{"codex: hadron entry", `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"hadron team session record-pii-access --tool codex >/dev/null 2>&1 || exit 0","timeout":10}]}]}}`, true, true},
		{"codex: amalit entry only", `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"amalit team session record-pii-access --tool codex >/dev/null 2>&1 || exit 0","timeout":10}]}]}}`, false, true},
		{"codex: other hooks", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"hadron team session something-else"}]}]}}`, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, tool, file := t.TempDir(), "claude", filepath.Join(".claude", "settings.local.json")
			if c.codex {
				tool, file = "codex", "hooks.json"
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, file), []byte(c.body), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := HasLegacyPIIHook(tool, dir)
			if err != nil || got != c.want {
				t.Fatalf("HasLegacyPIIHook = %v, %v; want %v", got, err, c.want)
			}
		})
	}
	for _, tool := range []string{"claude", "codex"} {
		if got, err := HasLegacyPIIHook(tool, t.TempDir()); err != nil || got {
			t.Fatalf("%s, no file: %v, %v", tool, got, err)
		}
	}
}
