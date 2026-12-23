package config

import "testing"

// cli#4385 (pins and small fixes from the #4382 review).

// hostOf: a saved or given server that is not a full URL, or that differs in case, names the same host.
func TestHostRuleNormalisesTheServerHost4385(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetContext("team", "memory", "hrn:mem:team:m"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetContext("team", "server", "https://api.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	for _, given := range []string{"https://API.example.com", "API.example.com", "api.example.com/", "https://api.example.com:443/path"} {
		c = reload(t)
		c.SetServerOverride(given)
		if got := c.Memory(); got != "hrn:mem:team:m" {
			t.Errorf("--server %q: memory = %q, want the team context's (same host)", given, got)
		}
	}
	c = reload(t)
	c.SetServerOverride("https://api.example.com:8443")
	if got := c.Memory(); got != "" {
		t.Errorf("--server on another port still received the context's memory %q", got)
	}
}

// A context with no server of its own shares the top-level one even when nothing is saved for it: naming the default
// host explicitly must keep its values.
func TestServerlessContextKeepsItsValuesOnTheDefaultHost4385(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AMALIT_SERVER", "")
	t.Setenv(EnvContext, "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetContext("plain", "memory", "hrn:mem:plain:m"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("plain"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"flag", "env"} {
		c = reload(t)
		if name == "flag" {
			c.SetServerOverride(DefaultServer)
		} else {
			t.Setenv("AMALIT_SERVER", DefaultServer)
		}
		if got := c.Memory(); got != "hrn:mem:plain:m" {
			t.Errorf("%s naming the default host: memory = %q", name, got)
		}
		t.Setenv("AMALIT_SERVER", "")
	}
}

// config set server refuses a value that cannot name a server (the host rule compares hosts).
func TestSetServerRefusesAValueWithoutAHost4385(t *testing.T) {
	c := ctxFixture(t)
	for _, bad := range []string{"srv.example.com", "ftp://srv.example.com", "https://", "not a url"} {
		if err := c.Set("server", bad); err == nil {
			t.Errorf("Set(server, %q) was accepted", bad)
		}
	}
	if err := c.Set("server", "https://srv.example.com"); err != nil {
		t.Errorf("a full https URL was refused: %v", err)
	}
	if err := c.Set("server", ""); err != nil {
		t.Errorf("clearing the server was refused: %v", err)
	}
}

// BLIND F1/F3: machine-wide keys and the saved context name are not touched by the host rule, and a context whose last
// key was unset is still a context that a later setter may write into.
func TestMachineWideKeysAndAnEmptiedContext4385(t *testing.T) {
	c := ctxFixture(t)
	if err := c.Set("skills.installPrompt", "false"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	for _, override := range []string{"", "https://third.example"} {
		c = reload(t)
		c.SetServerOverride(override)
		if c.SkillsInstallPrompt() {
			t.Errorf("override %q: skills.installPrompt reset to its default", override)
		}
		if got, _ := c.Get("skills.installPrompt"); got != "false" {
			t.Errorf("override %q: Get(skills.installPrompt) = %q", override, got)
		}
		if got, _ := c.Get("context"); got != "team" {
			t.Errorf("override %q: Get(context) = %q, want the active name", override, got)
		}
	}
	c = reload(t)
	if err := c.Set("memory", "hrn:mem:t:m"); err != nil {
		t.Fatal(err)
	}
	if err := reload(t).Unset("memory"); err != nil {
		t.Fatal(err)
	}
	if err := reload(t).Unset("server"); err != nil {
		t.Fatal(err)
	}
	// "team" now holds no key at all, yet exists: a setter must still write into it.
	if _, ok := reload(t).Contexts()["team"]; !ok {
		t.Fatal("a context emptied key by key vanished")
	}
	if err := reload(t).Set("memory", "hrn:mem:t:again"); err != nil {
		t.Fatalf("setting into an emptied context: %v", err)
	}
	if got := reload(t).Memory(); got != "hrn:mem:t:again" {
		t.Errorf("memory = %q", got)
	}
}

// `config get context` names the context this process uses, whether the flag, AMALIT_CONTEXT or the saved key chose it.
func TestGetContextNamesTheEffectiveOne4385(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	if err := c.UseContext("us"); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get("context"); got != "us" {
		t.Errorf("Get(context) with --context us = %q, want us", got)
	}
}

// Unset into a context another process removed is refused, not recreated (pins the refusal the Set test covers).
func TestUnsetRefusesARemovedContext4385(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetContext("team", "memory", "hrn:mem:t:m"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	stale := reload(t)
	if err := reload(t).RemoveContext("team"); err != nil {
		t.Fatal(err)
	}
	if err := stale.Unset("memory"); err == nil {
		t.Fatal("Unset into a removed context must be refused")
	}
	if _, ok := reload(t).Contexts()["team"]; ok {
		t.Fatal("the removed context came back")
	}
}
