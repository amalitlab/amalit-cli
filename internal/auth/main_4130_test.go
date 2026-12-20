package auth

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// cli#4130: no test in this package may write into the developer's real
// config or state home. A lock file left in ~/.config/amalit makes the first
// real amalit run on that machine skip copying hadron's settings. A test that
// needs its own home still calls t.Setenv, which overrides this.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "amalit-auth-tests-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "sandbox: %v\n", err)
		os.Exit(1)
	}
	for _, v := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		if err := os.Setenv(v, filepath.Join(dir, v)); err != nil {
			fmt.Fprintf(os.Stderr, "sandbox: %v\n", err)
			os.Exit(1)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
