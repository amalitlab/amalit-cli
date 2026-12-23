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
	seed := func(t *testing.T) {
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
	}
	seed(t)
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
	for k, want := range map[string]string{"server": "https://top.example", "app": "hrn:app:t:a", "memory": "hrn:mem:t:m", "context": "team"} {
		if got, _ := before[k].(string); got != want {
			t.Fatalf("the file holds %s = %q after the setup writes, want %q", k, got, want)
		}
	}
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
			seed(t)
			before := snapshot()
			if err := write(reload(t)); err != nil {
				t.Fatal(err)
			}
			after := snapshot()
			// Every top-level value is unchanged by every write above, except the one the write is about.
			for _, k := range []string{"server", "app", "memory", "spec_memory", "org", "scope", "skills.installPrompt"} {
				if got, want := after[k], before[k]; got != want {
					t.Errorf("%s changed the top-level %s from %v to %v", name, k, want, got)
				}
			}
			// Every context value is unchanged, except the one this write names.
			wantCtx := map[string]map[string]string{"team": {}, "us": {}}
			for _, n := range []string{"team", "us"} {
				for _, k := range ContextKeys {
					wantCtx[n][k] = n + "-" + k
				}
			}
			switch name {
			case "an active-context Set":
				wantCtx["team"]["app"] = "hrn:app:team:changed"
			case "an active-context Unset":
				delete(wantCtx["team"], "scope")
			case "SetContext on the other context":
				wantCtx["us"]["org"] = "us.changed"
			}
			ctxs, _ := after["contexts"].(map[string]any)
			for n, want := range wantCtx {
				tbl, _ := ctxs[n].(map[string]any)
				if len(tbl) != len(want) {
					t.Errorf("%s left context %q with %v, want %v", name, n, tbl, want)
				}
				for k, w := range want {
					if got, _ := tbl[k].(string); got != w {
						t.Errorf("%s: context %s.%s = %q, want %q", name, n, k, got, w)
					}
				}
			}
			if name == "SetActiveContext" {
				if got, _ := after["context"].(string); got != "us" {
					t.Errorf("saved context = %q, want us", got)
				}
			}
		})
	}
}

// cli#4383 (BLIND F1, LOCAL F1, UX): a saved setting belongs to a server. A context made for a second server must not
// receive the first server's App, memory or org, and --server / AMALIT_SERVER naming another host must not receive the
// values that belonged to the one it replaced.
func TestSavedSettingsApplyOnlyToTheirOwnServer4383(t *testing.T) {
	c := ctxFixture(t) // contexts "team" (team.example) and "us" (us.example), no top-level settings yet
	for k, v := range map[string]string{"app": "hrn:app:top:a", "memory": "hrn:mem:top:m", "org": "top.example", "scope": "global", "spec_memory": "hrn:mem:top:s"} {
		if err := c.Set(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.SetContext("team", "memory", "hrn:mem:team:m"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	if got := c.Memory(); got != "hrn:mem:team:m" {
		t.Errorf("the context's own memory = %q", got)
	}
	for name, got := range map[string]string{"app": c.App(), "org": c.Org(), "scope": c.Scope(), "spec_memory": c.SpecMemory()} {
		if got != "" {
			t.Errorf("context team (server team.example) inherited the default server's %s = %q", name, got)
		}
	}
	// --server naming the default host: the default server's values apply, the context's do not.
	c.SetServerOverride(DefaultServer)
	if got := c.Memory(); got != "hrn:mem:top:m" {
		t.Errorf("--server <default host>: memory = %q, want the top-level one", got)
	}
	// --server naming a third host: nothing saved applies.
	c.SetServerOverride("https://third.example")
	if got := c.Memory() + c.App() + c.Org(); got != "" {
		t.Errorf("--server <third host> still received saved settings: %q", got)
	}
	// --server naming the context's own host keeps the context's values.
	c.SetServerOverride("https://team.example")
	if got := c.Memory(); got != "hrn:mem:team:m" {
		t.Errorf("--server <context host>: memory = %q", got)
	}
	// AMALIT_SERVER behaves the same.
	c.SetServerOverride("")
	t.Setenv("AMALIT_SERVER", DefaultServer)
	if got := c.Memory(); got != "hrn:mem:top:m" {
		t.Errorf("AMALIT_SERVER=<default host>: memory = %q", got)
	}
	// A context that sets no server of its own shares the top-level one, so it falls back to the top-level values.
	t.Setenv("AMALIT_SERVER", "")
	if err := c.SetContext("plain", "memory", "hrn:mem:plain:m"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("plain"); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	if c.Memory() != "hrn:mem:plain:m" || c.App() != "hrn:app:top:a" {
		t.Errorf("a server-less context: memory=%q app=%q, want its own memory and the top-level app", c.Memory(), c.App())
	}
}

// cli#4383 (BLIND F4): a context another process removed is not recreated by a later setter.
func TestSetterRefusesARemovedContext4383(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	stale := reload(t)
	if err := reload(t).RemoveContext("team"); err != nil {
		t.Fatal(err)
	}
	if err := stale.Set("app", "hrn:app:x:y"); err == nil {
		t.Fatal("Set into a context removed by another process must be refused")
	}
	if _, ok := reload(t).Contexts()["team"]; ok {
		t.Fatal("the removed context came back")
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
