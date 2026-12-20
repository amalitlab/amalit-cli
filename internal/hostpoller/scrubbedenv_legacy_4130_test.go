package hostpoller

import (
	"strings"
	"testing"
)

// #4130: before v2.0.0 the CLI named its credentials HADRON_*. A poller whose
// environment still carries one must not pass it to the agents it launches.
func TestLaunchedAgentGetsNoPreRenameCredential4130(t *testing.T) {
	// The credentials, and the variables a poller sets in the agents it launches
	// (the agent pid in particular is a security-relevant ancestor pid).
	env := agentEnv([]string{"HADRON_TOKEN=t", "HADRON_HOST_KEY=k", "HADRON_LAUNCH_GRANT=g", "AMALIT_TOKEN=t2",
		"HADRON_AGENT_PID=1", "HADRON_START_SETTINGS_APPLIED=1", "HADRON_RECORD_TRANSCRIPT=1",
		"HADRON_LAUNCHED_WORKER=w", "HADRON_LAUNCHED_SERVER=s", "HADRON_LAUNCH_FAMILY=claude", "PATH=/bin"}, "")
	if got := strings.Join(env, ","); got != "PATH=/bin" {
		t.Fatalf("launched environment = %q, want PATH only", got)
	}
}
