//go:build !windows

package team

import (
	"slices"
	"testing"
)

// The detached helper talks to Orca's CLI and reads local files. It inherits an allowlist, never the agent's whole
// environment: no token, key, grant, agent pid or API key of the agent reaches it.
func TestClearHelperEnvironmentIsAnAllowlist4142(t *testing.T) {
	in := []string{
		"PATH=/usr/bin", "HOME=/home/u", "USER=u", "TMPDIR=/tmp", "LANG=C", "LC_ALL=C", "XDG_CONFIG_HOME=/home/u/.config",
		"ORCA_USER_DATA_PATH=/home/u/.orca", GitDirEnv + "=/w/.git",
		"AMALIT_TOKEN=secret", "AMALIT_HOST_KEY=hk_secret", "AMALIT_LAUNCH_GRANT=hlg_secret", AgentPIDEnv + "=123",
		"ANTHROPIC_API_KEY=sk-secret", "OPENAI_API_KEY=sk-secret", "HADRON_TOKEN=secret", "GITHUB_TOKEN=ghp_secret", "SSH_AUTH_SOCK=/tmp/agent",
		OrcaTerminalHandleEnv + "=term_c", // the handle travels in the request file, not the environment
	}
	got := helperEnv(in)
	for _, keep := range []string{"PATH=/usr/bin", "HOME=/home/u", "LANG=C", "LC_ALL=C", "XDG_CONFIG_HOME=/home/u/.config", "ORCA_USER_DATA_PATH=/home/u/.orca", GitDirEnv + "=/w/.git"} {
		if !slices.Contains(got, keep) {
			t.Errorf("the helper needs %q", keep)
		}
	}
	for _, kv := range got {
		for _, bad := range []string{"AMALIT_TOKEN", "AMALIT_HOST_KEY", "AMALIT_LAUNCH_GRANT", AgentPIDEnv, "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "HADRON_TOKEN", "GITHUB_TOKEN", "SSH_AUTH_SOCK"} {
			if len(kv) >= len(bad) && kv[:len(bad)] == bad {
				t.Errorf("a secret reached the helper: %q", bad)
			}
		}
	}
	// ORCA_TERMINAL_HANDLE matches the ORCA_ prefix; the helper must not be steered by it (it takes the handle from the
	// request), so it is dropped explicitly.
	if slices.Contains(got, OrcaTerminalHandleEnv+"=term_c") {
		t.Errorf("the helper's terminal comes from its request, not its environment")
	}
}
