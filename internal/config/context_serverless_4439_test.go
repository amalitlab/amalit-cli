package config

import (
	"strings"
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
	before := configBytes4392(t)
	if err := reload(t).Set("org", "o1"); err == nil || exitcode.FromError(err) != exitcode.Usage {
		t.Errorf("Set org in the active server-less context: err = %v, want a usage refusal", err)
	}
	if string(configBytes4392(t)) != string(before) {
		t.Error("the refused Set changed config.toml")
	}
	if err := reload(t).Unset("org"); err != nil {
		t.Errorf("Unset of a setting the server-less context does not hold: %v", err)
	}

	// And a server given in the same write is fine.
	if err := reload(t).SetContextValues("empty", map[string]string{"server": "https://e.example", "org": "o1"}); err != nil {
		t.Errorf("server and org together were refused: %v", err)
	}
}

// A context file written before this rule can hold a server-less context with settings. It can be pared down one key at a
// time to empty (a write that only removes), given a server, or removed; nothing may be added to it or changed in it.
func TestALegacyServerlessContextCanBeParedDownRepairedOrRemoved4439(t *testing.T) {
	ctxFixture(t)
	legacyServerless4439(t, "old", map[string]string{"org": "o1", "scope": "s1", "memory": "m1"})

	for name, write := range map[string]func(*Config) error{
		"adding a setting":    func(c *Config) error { return c.SetContextValues("old", map[string]string{"app": "a1"}) },
		"changing a setting":  func(c *Config) error { return c.SetContextValues("old", map[string]string{"org": "o2"}) },
		"SetContext changing": func(c *Config) error { return c.SetContext("old", "org", "o2") },
	} {
		before := configBytes4392(t)
		if err := write(reload(t)); err == nil || exitcode.FromError(err) != exitcode.Usage {
			t.Errorf("%s on a server-less context: err = %v, want a usage refusal", name, err)
		}
		if string(configBytes4392(t)) != string(before) {
			t.Errorf("%s: a refusal changed config.toml", name)
		}
	}

	t.Setenv(EnvContext, "old")
	for _, key := range []string{"org", "scope"} {
		if err := reload(t).Unset(key); err != nil {
			t.Fatalf("unset %s of a server-less context was refused: %v", key, err)
		}
	}
	if err := reload(t).Set("memory", ""); err != nil {
		t.Fatalf("clearing the last setting through Set: %v", err)
	}
	if got := reload(t).Contexts()["old"]; len(got) != 0 {
		t.Errorf("after paring down: %v, want it empty", got)
	}

	legacyServerless4439(t, "old2", map[string]string{"org": "o1", "scope": "s1"})
	t.Setenv(EnvContext, "")
	if err := reload(t).SetContextValues("old2", map[string]string{"org": "", "scope": ""}); err != nil {
		t.Errorf("clearing every setting in one write was refused: %v", err)
	}
	legacyServerless4439(t, "old3", map[string]string{"org": "o1"})
	if err := reload(t).SetContextValues("old3", map[string]string{"server": "https://o.example"}); err != nil {
		t.Errorf("giving the legacy context a server was refused: %v", err)
	}
	if err := reload(t).RemoveContext("old3"); err != nil {
		t.Errorf("removing it: %v", err)
	}
}

// The refusal names the context and the step that works, and a refused SetContext leaves nothing behind, in memory or in
// the file.
func TestServerlessRefusalNamesTheContextAndTheRepair4439(t *testing.T) {
	c := ctxFixture(t)
	err := c.SetContext("fresh", "org", "o1")
	if err == nil || exitcode.FromError(err) != exitcode.Usage {
		t.Fatalf("a new context with a non-server key: err = %v, want a usage refusal", err)
	}
	for _, want := range []string{"context fresh", "amalit context add fresh --server <url>", "amalit context rm fresh"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q lacks %q", err, want)
		}
	}
	if _, ok := c.Contexts()["fresh"]; ok {
		t.Error("a refused SetContext left an empty context in memory")
	}
	if _, ok := reload(t).Contexts()["fresh"]; ok {
		t.Error("a refused SetContext created the context on disk")
	}

	// Removing the server of a context that holds settings: the advice is to unset the settings first, and it works.
	if err := c.SetContextValues("team", map[string]string{"org": "o1"}); err != nil {
		t.Fatal(err)
	}
	err = reload(t).SetContextValues("team", map[string]string{"server": ""})
	if err == nil || !strings.Contains(err.Error(), "amalit context unset team <key>") {
		t.Errorf("removal message = %v, want it to name 'amalit context unset team <key>'", err)
	}
}

// legacyServerless4439 writes a server-less context that holds settings straight into the file, the shape an older CLI
// could leave behind. No setter can make it any more (amalit-cli#4439); the read side must still treat it as it did.
func legacyServerless4439(t *testing.T, name string, values map[string]string) {
	t.Helper()
	c := reload(t)
	if err := WithLock(func() error {
		if err := c.reload(); err != nil {
			return err
		}
		c.contexts[name] = values
		return c.write()
	}); err != nil {
		t.Fatal(err)
	}
}
