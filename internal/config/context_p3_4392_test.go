package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#4392 F12: the http(s)-with-a-host rule for a server URL has one definition, used by `context add` and
// `config set server`.
func TestValidServerURLIsTheOneRule4392(t *testing.T) {
	for in, want := range map[string]bool{
		"https://srv.example.com":      true,
		"http://localhost:8080":        true,
		"https://[::1]:8443/x":         true,
		"srv.example.com":              false,
		"ftp://srv.example.com":        false,
		"https://":                     false,
		"not a url":                    false,
		"":                             false,
		"https://us\x7fer@h.example/x": false,
	} {
		if got := ValidServerURL(in); got != want {
			t.Errorf("ValidServerURL(%q) = %v, want %v", in, got, want)
		}
	}
}

func configBytes4392(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "amalit", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// hadron-cli#4392 F15 (folded from the command-level "nothing half written" case): a refused SetContextValues leaves
// config.toml byte for byte as it was, and says so with a usage refusal (exit 2), whether the refusal is an unknown key
// beside a clear, or the server rule.
func TestSetContextValuesRefusalLeavesTheFileUnchangedWithExit24392(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetContextValues("team", map[string]string{"org": "o1", "scope": "s1"}); err != nil {
		t.Fatal(err)
	}
	for name, values := range map[string]map[string]string{
		"an unknown key beside a clear and a write": {"scope": "", "org": "o2", "not_a_key": "y"},
		"the server, while other settings remain":   {"server": ""},
	} {
		before := configBytes4392(t)
		err := reload(t).SetContextValues("team", values)
		if err == nil || exitcode.FromError(err) != exitcode.Usage {
			t.Errorf("%s: err = %v (exit %d), want a usage refusal", name, err, exitcode.FromError(err))
		}
		if after := configBytes4392(t); string(after) != string(before) {
			t.Errorf("%s: a refusal changed config.toml\nbefore:\n%s\nafter:\n%s", name, before, after)
		}
	}
}
