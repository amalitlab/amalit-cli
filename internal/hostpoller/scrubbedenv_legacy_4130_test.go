package hostpoller

import (
	"strings"
	"testing"
)

// #4130: before v2.0.0 the CLI named its credentials HADRON_*. A poller whose
// environment still carries one must not pass it to the agents it launches.
func TestLaunchedAgentGetsNoPreRenameCredential4130(t *testing.T) {
	env := agentEnv([]string{"HADRON_TOKEN=t", "HADRON_HOST_KEY=k", "HADRON_LAUNCH_GRANT=g", "AMALIT_TOKEN=t2", "PATH=/bin"}, "")
	if got := strings.Join(env, ","); got != "PATH=/bin" {
		t.Fatalf("launched environment = %q, want PATH only", got)
	}
}
