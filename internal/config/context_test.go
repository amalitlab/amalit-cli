package config

import (
	"testing"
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
