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
	}{
		{"hadron entry", `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"hadron team session record-pii-access --tool claude >/dev/null 2>&1 || exit 0","timeout":10}]}]}}`, true},
		{"amalit entry only", `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"amalit team session record-pii-access --tool claude >/dev/null 2>&1 || exit 0","timeout":10}]}]}}`, false},
		{"other hooks", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"hadron team session something-else"}]}]}}`, false},
		{"no hooks", `{}`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.local.json"), []byte(c.body), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := HasLegacyPIIHook("claude", dir)
			if err != nil || got != c.want {
				t.Fatalf("HasLegacyPIIHook = %v, %v; want %v", got, err, c.want)
			}
		})
	}
	if got, err := HasLegacyPIIHook("claude", t.TempDir()); err != nil || got {
		t.Fatalf("no file: %v, %v", got, err)
	}
}
