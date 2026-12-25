package cmdutil

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
)

// cli#4405 / cor:agt:020:03: with the launched server named and no sign-in
// there, a command refuses naming THAT server. It never falls back to the
// default server, and a sign-in saved for the default is never offered to it.
func TestLaunchedServerWithNoSignInRefusesNamingItAndFallsBackToNothing4405(t *testing.T) {
	const launched = "https://launched.example"
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(store.EnvToken, "")
	t.Setenv("AMALIT_SERVER", "")
	t.Setenv(config.EnvLaunchedServer, launched)

	f := NewFactory()
	f.TokenStoreFn = func() store.Store {
		return fixedStore{auth.TokenKey(config.DefaultServer): "default-host-token"}
	}
	server, err := f.Server()
	if err != nil || server != launched {
		t.Fatalf("Server() = %q, %v; want the launched server", server, err)
	}
	_, err = f.GraphQLClient()
	if err == nil {
		t.Fatal("a client was built with no sign-in on the launched server")
	}
	msg := err.Error()
	if !strings.Contains(msg, "not signed in to "+launched) {
		t.Errorf("refusal does not name the launched server: %q", msg)
	}
	if strings.Contains(msg, config.DefaultServer) || strings.Contains(msg, "default-host-token") {
		t.Errorf("refusal reaches for the default server or its token: %q", msg)
	}
}

// --server still names another server when the launched pair is set: the flag
// wins, and the launched server is not consulted.
func TestServerFlagBeatsTheLaunchedServer4405(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AMALIT_SERVER", "")
	t.Setenv(config.EnvLaunchedServer, "https://launched.example")
	f := NewFactory()
	f.ServerFlag = "https://flag.example"
	if got, err := f.Server(); err != nil || got != "https://flag.example" {
		t.Errorf("Server() = %q, %v", got, err)
	}
}

// AMALIT_TOKEN is not scoped to a host (cli#4405 BLIND F2): when it is set it
// goes to whichever server resolves, which with the launched pair set and
// nothing explicit is the launched one, exactly as it goes to --server or
// AMALIT_SERVER. A sign-in stored for another host is never offered to it.
func TestEnvTokenGoesToTheResolvedLaunchedServer4405(t *testing.T) {
	const launched = "https://launched.example"
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AMALIT_SERVER", "")
	t.Setenv(config.EnvLaunchedServer, launched)
	t.Setenv(store.EnvToken, "env-token")
	f := NewFactory()
	f.TokenStoreFn = func() store.Store {
		return fixedStore{auth.TokenKey(config.DefaultServer): "default-host-token"}
	}
	server, err := f.Server()
	if err != nil || server != launched {
		t.Fatalf("Server() = %q, %v", server, err)
	}
	token, source, err := f.Token()
	if err != nil || token != "env-token" || source != auth.SourceEnv {
		t.Fatalf("Token() = %q, %v, %v: want the env token, from the environment", token, source, err)
	}
}

// AMALIT_SERVER and a server saved in config.toml both beat the launched one
// through the factory too, not only through the config package.
func TestEnvServerAndSavedServerBeatTheLaunchedServer4405(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(config.EnvLaunchedServer, "https://launched.example")
	t.Setenv("AMALIT_SERVER", "https://env.example")
	if got, err := NewFactory().Server(); err != nil || got != "https://env.example" {
		t.Errorf("AMALIT_SERVER: Server() = %q, %v", got, err)
	}
	t.Setenv("AMALIT_SERVER", "")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set("server", "https://saved.example"); err != nil {
		t.Fatal(err)
	}
	if got, err := NewFactory().Server(); err != nil || got != "https://saved.example" {
		t.Errorf("saved server: Server() = %q, %v", got, err)
	}
}
