package api

import (
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3557: one pinned exit-code row per code hadron-server#5839 names for
// purgeDeletedAgents, read through MapError (the gate's delta 3).
func TestPurgeDeletedAgentsRefusalExitCodes3557(t *testing.T) {
	for code, want := range map[string]int{
		"FORBIDDEN":           exitcode.Forbidden,
		"AGENT_PURGE_REFUSED": exitcode.Conflict,
	} {
		if got := exitcode.FromError(MapError(gqlErr(code))); got != want {
			t.Errorf("%s: exit %d, want %d", code, got, want)
		}
	}
}
