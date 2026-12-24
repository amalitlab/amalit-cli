package config

import (
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// amalit-cli#4439: the refusal is by the result. Every writer that would leave a context with settings and no server
// of its own is refused (usage, exit 2) with the file untouched, whatever the context held before.
func TestNoWriteLeavesAServerlessContextWithSettings4439(t *testing.T) {
	c := ctxFixture(t)
	// An empty server-less context is the one legal shape: a server-only context after its server is unset.
	if err := c.SetContextValues("empty", map[string]string{"server": "https://e.example"}); err != nil {
		t.Fatal(err)
	}
	if err := reload(t).SetContextValues("empty", map[string]string{"server": ""}); err != nil {
		t.Fatalf("clearing the server of a server-only context: %v", err)
	}

	for name, write := range map[string]func(*Config) error{
		"SetContextValues adds a setting to it": func(c *Config) error {
			return c.SetContextValues("empty", map[string]string{"org": "o1"})
		},
		"SetContext adds a setting to it": func(c *Config) error { return c.SetContext("empty", "scope", "s1") },
	} {
		before := configBytes4392(t)
		err := write(reload(t))
		if err == nil || exitcode.FromError(err) != exitcode.Usage {
			t.Errorf("%s: err = %v (exit %d), want a usage refusal", name, err, exitcode.FromError(err))
		}
		if after := configBytes4392(t); string(after) != string(before) {
			t.Errorf("%s: a refusal changed config.toml", name)
		}
	}

	// The active-context setters (config set / unset) are the same rule.
	t.Setenv(EnvContext, "empty")
	ac := reload(t)
	if err := ac.Set("org", "o1"); err == nil || exitcode.FromError(err) != exitcode.Usage {
		t.Errorf("Set org in the active server-less context: err = %v, want a usage refusal", err)
	}

	// And a server given in the same write is fine.
	if err := reload(t).SetContextValues("empty", map[string]string{"server": "https://e.example", "org": "o1"}); err != nil {
		t.Errorf("server and org together were refused: %v", err)
	}
}

// A context file written before this rule can hold a server-less context with settings. Clearing one of two settings
// leaves it in the refused shape; the way out is to give it a server, or to remove the context.
func TestALegacyServerlessContextCanBeRepairedOrRemoved4439(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetContextValues("old", map[string]string{"server": "https://o.example", "org": "o1", "scope": "s1"}); err != nil {
		t.Fatal(err)
	}
	// Reach the legacy shape directly (no command can any more).
	c = reload(t)
	delete(c.contexts["old"], "server")
	if err := WithLock(func() error { return c.write() }); err != nil {
		t.Fatal(err)
	}
	if err := reload(t).SetContextValues("old", map[string]string{"org": ""}); err == nil {
		t.Error("clearing one of two settings of a server-less context left a refused shape and was accepted")
	}
	if err := reload(t).SetContextValues("old", map[string]string{"server": "https://o.example"}); err != nil {
		t.Errorf("giving the legacy context a server was refused: %v", err)
	}
	if err := reload(t).RemoveContext("old"); err != nil {
		t.Errorf("removing it: %v", err)
	}
}

// legacyServerless4439 writes a server-less context that holds settings straight into the file, the shape an older CLI
// could leave behind. No setter can make it any more (amalit-cli#4439); the read side must still treat it as it did.
func legacyServerless4439(t *testing.T, values map[string]string) {
	t.Helper()
	c := reload(t)
	if err := WithLock(func() error {
		if err := c.reload(); err != nil {
			return err
		}
		c.contexts["plain"] = values
		return c.write()
	}); err != nil {
		t.Fatal(err)
	}
}
