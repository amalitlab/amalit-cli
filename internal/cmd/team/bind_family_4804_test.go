package team

import (
	"strings"
	"testing"
)

// cli#4804: bindOwnModel's boundaries, with the tool's report stood in. The command-level rows (the wire, stderr, exit codes)
// are in internal/cmd/session_start_family_4804_test.go.
func TestBindOwnModelBoundaries4804(t *testing.T) {
	calls := 0
	old := ownModelReader
	t.Cleanup(func() { ownModelReader = old })
	ownModelReader = func(tool string) (string, bool) { calls++; return "claude-sonnet-5-5", true }
	for name, tc := range map[string]struct {
		model       string
		familyGiven bool
		launched    bool
		want        string
		read        bool
	}{
		"nothing given reads the tool":       {"", false, false, "claude-sonnet-5-5", true},
		"a --model given is kept, not read":  {"claude-opus-5-5", false, false, "claude-opus-5-5", false},
		"--family given reads nothing":       {"", true, false, "", false},
		"a host launch records its own path": {"", false, true, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			calls = 0
			var errOut strings.Builder
			got := bindOwnModel(&errOut, tc.model, "claude-code", tc.familyGiven, tc.launched)
			if got != tc.want || (calls == 1) != tc.read {
				t.Errorf("model %q after %d reads, want %q with read=%v", got, calls, tc.want, tc.read)
			}
			if errOut.Len() != 0 {
				t.Errorf("a bind with a source or a launch says nothing: %q", errOut.String())
			}
		})
	}
}

// The not-recorded note names the missing source in fixed words: it never echoes a path, and a --tool value only inside quotes.
func TestNoteFamilyNotRecordedIsFixedWords4804(t *testing.T) {
	for _, tool := range []string{"", "some-ide", "claude-code"} {
		n := noteFamilyNotRecorded(tool)
		for _, want := range []string{"family not recorded", "NO_FAMILY", "set-model", "--family"} {
			if !strings.Contains(n, want) {
				t.Errorf("tool %q: note lacks %q: %s", tool, want, n)
			}
		}
		// the only text that is not fixed words is the --tool value, quoted; a path-like tool value must not turn into a path read
		if rest := strings.ReplaceAll(n, "`amalit team session set-model <model> --family <family>`", ""); strings.Contains(rest, "/") || strings.Contains(rest, "home") {
			t.Errorf("tool %q: a path-like text in %s", tool, n)
		}
	}
}

func TestNativeToolForNamesOnlyToolsWithAReport4804(t *testing.T) {
	for in, want := range map[string]string{"claude-code": "claude", " Claude ": "claude", "codex": "codex", "glm": "", "kimi": "", "": "", "some-ide": ""} {
		if got := nativeToolFor(in); got != want {
			t.Errorf("nativeToolFor(%q) = %q, want %q", in, got, want)
		}
	}
}
