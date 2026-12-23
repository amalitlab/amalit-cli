package cmdutil

import (
	"os"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/config"
)

// See internal/config/main_4405_test.go: no inherited launched server.
func TestMain(m *testing.M) {
	_ = os.Unsetenv(config.EnvLaunchedServer)
	os.Exit(m.Run())
}
