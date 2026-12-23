package config

import (
	"os"
	"testing"
)

// A poller-launched shell carries AMALIT_LAUNCHED_SERVER, which now chooses the
// server (cli#4405). Tests that mean "no launched server" must not inherit it;
// the ones that need it set it themselves.
func TestMain(m *testing.M) {
	_ = os.Unsetenv(EnvLaunchedServer)
	os.Exit(m.Run())
}
