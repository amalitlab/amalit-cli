package hostpoller

import "testing"

// cli#4628 slice 2: the relaunch grant is its own variable and the host's scrub list carries it, so a host never hands its own
// parent's relaunch grant to an agent it starts.
func TestScrubbedEnvCarriesTheRelaunchGrant4628(t *testing.T) {
	for _, v := range scrubbedEnv {
		if v == "AMALIT_RELAUNCH_GRANT" {
			return
		}
	}
	t.Fatal("AMALIT_RELAUNCH_GRANT is not in the host's scrub list")
}
