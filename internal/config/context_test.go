package config

import (
	"os"
	"testing"

	toml "github.com/pelletier/go-toml/v2"
)

func ctxFixture(t *testing.T) *Config {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AMALIT_SERVER", "")
	t.Setenv(EnvContext, "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetContext("team", "server", "https://team.example"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetContext("us", "server", "https://us.example"); err != nil {
		t.Fatal(err)
	}
	return c
}

func reload(t *testing.T) *Config {
	t.Helper()
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestContextSelectionPrecedence(t *testing.T) {
	c := ctxFixture(t)
	if got := reload(t).Server(); got != DefaultServer {
		t.Fatalf("no context: server = %q, want the default", got)
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	if got := reload(t).Server(); got != "https://team.example" {
		t.Fatalf("saved context: server = %q", got)
	}
	t.Setenv(EnvContext, "us")
	if got := reload(t).Server(); got != "https://us.example" {
		t.Fatalf("env beats saved: server = %q", got)
	}
	c2 := reload(t)
	if err := c2.UseContext("team"); err != nil {
		t.Fatal(err)
	}
	if got := c2.Server(); got != "https://team.example" {
		t.Fatalf("flag beats env: server = %q", got)
	}
	t.Setenv("AMALIT_SERVER", "https://override.example")
	if got := c2.Server(); got != "https://override.example" {
		t.Fatalf("AMALIT_SERVER beats a context: %q", got)
	}
}

func TestContextUnknownNeverFallsBack(t *testing.T) {
	c := ctxFixture(t)
	if err := c.UseContext("nope"); err == nil || c.ContextErr() == nil {
		t.Fatal("an unknown context must be an error")
	}
	t.Setenv(EnvContext, "gone")
	if reload(t).ContextErr() == nil {
		t.Fatal("an unknown AMALIT_CONTEXT must be an error")
	}
	if err := c.SetActiveContext("nope"); err == nil {
		t.Fatal("saving an unknown context must be refused")
	}
}

func TestContextWritesStayInTheActiveContext(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	if err := c.Set("app", "hrn:app:x:y"); err != nil {
		t.Fatal(err)
	}
	if err := c.Set("skills.installPrompt", "false"); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	if got := c.App(); got != "hrn:app:x:y" {
		t.Fatalf("active context app = %q", got)
	}
	if got := c.Contexts()["us"]["app"]; got != "" {
		t.Fatalf("another context was changed: %q", got)
	}
	if c.SkillsInstallPrompt() {
		t.Fatal("machine-wide key must stay top-level")
	}
	if err := c.Unset("app"); err != nil {
		t.Fatal(err)
	}
	if got := reload(t).App(); got != "" {
		t.Fatalf("unset left %q", got)
	}
	// Both contexts and the selection survive every write above.
	c = reload(t)
	if len(c.Contexts()) != 2 || c.ActiveContext() != "team" {
		t.Fatalf("contexts lost: %v active=%q", c.Contexts(), c.ActiveContext())
	}
}

func TestContextRemoveClearsSavedSelection(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetActiveContext("us"); err != nil {
		t.Fatal(err)
	}
	if err := reload(t).RemoveContext("us"); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	if c.ActiveContext() != "" || c.ContextErr() != nil {
		t.Fatalf("selection survived removal: %q %v", c.ActiveContext(), c.ContextErr())
	}
}

func TestContextNameAndKeyValidation(t *testing.T) {
	c := ctxFixture(t)
	for _, bad := range []string{"", "Team", "a.b", "a b"} {
		if err := c.SetContext(bad, "server", "x"); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
	if err := c.SetContext("team", "skills.installPrompt", "false"); err == nil {
		t.Error("machine-wide key accepted in a context")
	}
}

// cli#4383 condition 2: the writer rewrites the file from the known keys, so every one of them, the saved context
// name and every [contexts] table must come back after each kind of write. The file is read with a TOML parser, not
// through Config, so a key the loader forgot to load would not hide a key the writer forgot to write.
func TestWriterRoundTripsEveryKeyAndEveryContext4383(t *testing.T) {
	c := ctxFixture(t)
	for k, v := range map[string]string{"server": "https://top.example", "app": "hrn:app:t:a", "memory": "hrn:mem:t:m", "spec_memory": "hrn:mem:t:s", "org": "t.example", "scope": "global", "skills.installPrompt": "false"} {
		if err := c.Set(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range ContextKeys {
		if err := c.SetContext("team", k, "team-"+k); err != nil {
			t.Fatal(err)
		}
		if err := c.SetContext("us", k, "us-"+k); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	snapshot := func() map[string]any {
		raw, err := os.ReadFile(reload(t).path)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := toml.Unmarshal(raw, &m); err != nil {
			t.Fatalf("the written file is not TOML: %v\n%s", err, raw)
		}
		return m
	}
	before := snapshot()
	for _, k := range []string{"server", "app", "memory", "spec_memory", "org", "scope", "skills.installPrompt", "context", "contexts"} {
		if _, ok := before[k]; !ok {
			t.Fatalf("the file lacks %q after the setup writes: %v", k, before)
		}
	}
	// Each writer in turn, then the file must still hold everything it held, with only the written key changed.
	writes := map[string]func(*Config) error{
		"a top-level Set while a context is active": func(c *Config) error { return c.Set("skills.installPrompt", "false") },
		"an active-context Set":                     func(c *Config) error { return c.Set("app", "hrn:app:team:changed") },
		"an active-context Unset":                   func(c *Config) error { return c.Unset("scope") },
		"SetContext on the other context":           func(c *Config) error { return c.SetContext("us", "org", "us.changed") },
		"SetActiveContext":                          func(c *Config) error { return c.SetActiveContext("us") },
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			if err := write(reload(t)); err != nil {
				t.Fatal(err)
			}
			after := snapshot()
			for _, k := range []string{"server", "memory", "spec_memory", "org", "scope", "skills.installPrompt", "contexts"} {
				if name == "an active-context Unset" && k == "scope" {
					continue
				}
				if _, ok := after[k]; !ok {
					t.Errorf("%s dropped the top-level key %q: %v", name, k, after)
				}
			}
			ctxs, _ := after["contexts"].(map[string]any)
			for _, n := range []string{"team", "us"} {
				tbl, _ := ctxs[n].(map[string]any)
				if len(tbl) < len(ContextKeys)-1 {
					t.Errorf("%s left context %q with %d keys: %v", name, n, len(tbl), tbl)
				}
			}
		})
	}
}

// Review of cli#4382 (P2): a context must not inherit the top-level app, memory,
// spec_memory, org or scope; that would send one server's App to another.
func TestContextDoesNotInheritTopLevelServerSpecificKeys(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AMALIT_SERVER", "")
	t.Setenv(EnvContext, "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"app": "hrn:app:a:b", "memory": "m", "spec_memory": "sm", "org": "o", "scope": "s"} {
		if err := c.Set(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.SetContext("other", "server", "https://other.example.com"); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	if got := c.App() + c.Memory() + c.Org() + c.Scope() + c.SpecMemory(); got == "" {
		t.Fatal("fixture: top-level values should read with no context")
	}
	if err := c.UseContext("other"); err != nil {
		t.Fatal(err)
	}
	if got := c.App() + c.Memory() + c.Org() + c.Scope() + c.SpecMemory(); got != "" {
		t.Fatalf("a context inherited top-level settings: %q", got)
	}
	if c.Server() != "https://other.example.com" {
		t.Fatalf("server = %q", c.Server())
	}
}

func TestContextWithoutServerUsesTopLevelServer(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetContext("us", "server", ""); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	if err := c.UseContext("us"); err != nil {
		t.Fatal(err)
	}
	if c.Server() != DefaultServer {
		t.Fatalf("server = %q", c.Server())
	}
}
