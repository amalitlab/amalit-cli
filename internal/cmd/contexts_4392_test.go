package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func configText4392(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "amalit", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// hadron-cli#4392 F10: `context unset` of a key the context never held says so (exit 0, nothing changed) instead of
// claiming it removed something.
func TestContextUnsetOfAnUnsetKeyIsHonest4392(t *testing.T) {
	testFactory(t)
	if _, _, err := run4385(t, "context", "add", "t", "--server", "https://a.example.com", "--scope", "s1"); err != nil {
		t.Fatal(err)
	}
	before := configText4392(t)
	for _, key := range []string{"org", "spec_memory", "spec-memory"} {
		out, _, err := run4385(t, "context", "unset", "t", key)
		if err != nil {
			t.Fatalf("unset %s of a never-set key: %v", key, err)
		}
		if strings.Contains(out, "removed") || !strings.Contains(out, "not set") {
			t.Errorf("unset %s of a never-set key printed %q, want a line saying it was not set", key, out)
		}
		if configText4392(t) != before {
			t.Errorf("unset %s of a never-set key changed config.toml", key)
		}
	}
	out, _, err := run4385(t, "context", "unset", "t", "scope")
	if err != nil || !strings.Contains(out, "removed") {
		t.Errorf("unset of a set key: out = %q, err = %v, want the removed line", out, err)
	}
}

// hadron-cli#4392 F11: `context unset` takes both spellings of the spec memory key, as `context add --spec-memory` and
// the stored key `spec_memory` are spelled.
func TestContextUnsetAcceptsBothSpellingsOfSpecMemory4392(t *testing.T) {
	for _, key := range []string{"spec_memory", "spec-memory"} {
		testFactory(t)
		if _, _, err := run4385(t, "context", "add", "t", "--server", "https://a.example.com", "--spec-memory", "hrn:mem:x:specs"); err != nil {
			t.Fatal(err)
		}
		out, _, err := run4385(t, "context", "unset", "t", key)
		if err != nil || !strings.Contains(out, "removed") {
			t.Fatalf("unset %s: out = %q, err = %v", key, out, err)
		}
		if got := contextValue4383(t, "t", "spec_memory"); got != "" {
			t.Errorf("unset %s left spec_memory = %q", key, got)
		}
		if _, _, err := run4385(t, "context", "unset", "t", "nonsense"); err == nil || exitCodeFor(err) != 2 {
			t.Errorf("a key a context cannot hold must still be a usage refusal: %v", err)
		}
	}
}

// hadron-cli#4392 F5 (LOCAL F3 of #4391): the sentence about clearing a setting in a context on the machine-wide server
// is in both `context --help` and `context unset --help`.
func TestContextHelpSaysClearingLetsTheMachineWideValueShow4392(t *testing.T) {
	testFactory(t)
	for _, argv := range [][]string{{"context", "--help"}, {"context", "unset", "--help"}} {
		out, _, err := run4385(t, argv...)
		if err != nil {
			t.Fatalf("%v: %v", argv, err)
		}
		flat := strings.Join(strings.Fields(out), " ")
		if !strings.Contains(flat, "lets the machine-wide value show again") {
			t.Errorf("%v: the help does not say that clearing a setting lets the machine-wide value show again", argv)
		}
	}
}
