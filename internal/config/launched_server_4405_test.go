package config

import (
	"os"
	"strings"
	"testing"
)

// cli#4405: a worker moved to another host resumes against the server it was
// launched for (AMALIT_LAUNCHED_SERVER). Precedence, highest first: --server,
// AMALIT_SERVER, the active context's server, a server in the config file, the
// launched server, the default.

const launched4405 = "https://launched.example"

func launchedFixture(t *testing.T, launched string) *Config {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AMALIT_SERVER", "")
	t.Setenv(EnvContext, "")
	t.Setenv(EnvLaunchedServer, launched)
	return reload(t)
}

func TestLaunchedServerIsUsedOnlyWhenNothingExplicitNamesOne4405(t *testing.T) {
	// Nothing saved, no flag: the launched server stands in for the default.
	c := launchedFixture(t, launched4405)
	if got := c.Server(); got != launched4405 {
		t.Fatalf("no explicit server: Server() = %q, want the launched one", got)
	}

	// --server wins (effectiveServer is what the host rule sees; the factory
	// answers Server() from the flag directly).
	c.SetServerOverride("https://flag.example")
	if got := c.effectiveServer(); got != "https://flag.example" {
		t.Errorf("--server: effectiveServer() = %q", got)
	}

	// AMALIT_SERVER wins over everything below it.
	t.Setenv("AMALIT_SERVER", "https://env.example")
	if got := reload(t).Server(); got != "https://env.example" {
		t.Errorf("AMALIT_SERVER: Server() = %q", got)
	}
	t.Setenv("AMALIT_SERVER", "")

	// A server written in the config file wins over the launched one.
	c = reload(t)
	if err := c.Set("server", "https://file.example"); err != nil {
		t.Fatal(err)
	}
	if got := reload(t).Server(); got != "https://file.example" {
		t.Errorf("config file server: Server() = %q, want it to beat the launched one", got)
	}

	// The active context's server wins over the file's.
	c = reload(t)
	if err := c.SetContext("team", "server", "https://team.example"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	if got := reload(t).Server(); got != "https://team.example" {
		t.Errorf("context server: Server() = %q, want it to beat the launched one", got)
	}
}

// A context with no server of its own, on a config with no server written,
// still takes the launched server (one that names a server keeps it: the test
// below).
func TestLaunchedServerWithAServerlessContext4405(t *testing.T) {
	c := launchedFixture(t, launched4405)
	if err := c.SetContext("plain", "memory", "hrn:mem:plain:m"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("plain"); err != nil {
		t.Fatal(err)
	}
	if got := reload(t).Server(); got != launched4405 {
		t.Errorf("serverless context: Server() = %q, want the launched one", got)
	}
}

// A person's own shell (no launched variable, or a blank one) is unchanged: the
// default, exactly as before.
func TestNoLaunchedServerLeavesThePersonsShellUnchanged4405(t *testing.T) {
	for _, v := range []string{"", "   "} {
		c := launchedFixture(t, v)
		if got := c.Server(); got != DefaultServer {
			t.Errorf("launched=%q: Server() = %q, want the default", v, got)
		}
	}
}

// The active context's server beats the launched one even when the config file
// names no server (the file-server case above would mask that branch).
func TestContextServerBeatsTheLaunchedServerWithNoFileServer4405(t *testing.T) {
	c := launchedFixture(t, launched4405)
	if err := c.SetContext("team", "server", "https://team.example"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	if got := reload(t).Server(); got != "https://team.example" {
		t.Errorf("Server() = %q, want the context's", got)
	}
}

// The host rule (cli#4383) sees the launched server as the host the command
// uses: a context saved for the default host does not send its memory to it.
func TestLaunchedServerIsTheHostTheHostRuleChecks4405(t *testing.T) {
	c := launchedFixture(t, "")
	if err := c.SetContext("plain", "memory", "hrn:mem:plain:m"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("plain"); err != nil {
		t.Fatal(err)
	}
	if got := reload(t).Memory(); got != "hrn:mem:plain:m" {
		t.Fatalf("setup: memory = %q", got)
	}
	t.Setenv(EnvLaunchedServer, launched4405)
	if got := reload(t).Memory(); got != "" {
		t.Errorf("memory saved for the default host reached the launched server: %q", got)
	}
}

// A server written in the file as blank or whitespace is not a choice: the
// launched server still applies, as it does for an unset one.
func TestBlankFileServerDoesNotShadowTheLaunchedServer4405(t *testing.T) {
	c := launchedFixture(t, launched4405)
	c.v.Set("server", "   ")
	if err := c.write(); err != nil {
		t.Fatal(err)
	}
	if got := reload(t).Server(); got != launched4405 {
		t.Errorf("Server() = %q, want the launched one past a blank file server", got)
	}
}

// The launched server is a fallback for THIS process: it is never written into
// config.toml by a command that saves other settings.
func TestLaunchedServerIsNeverPersisted4405(t *testing.T) {
	c := launchedFixture(t, launched4405)
	if err := c.Set("memory", "hrn:mem:acme:m"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(c.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "launched") || strings.Contains(string(raw), "server") {
		t.Errorf("config.toml carries a server after an unrelated set:\n%s", raw)
	}
	t.Setenv(EnvLaunchedServer, "")
	if got := reload(t).Server(); got != DefaultServer {
		t.Errorf("without the variable Server() = %q, want the default", got)
	}
}
