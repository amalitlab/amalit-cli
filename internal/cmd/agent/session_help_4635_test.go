package agent

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
)

// cli#4635: `agent session start` names the refusal an encrypted personal memory of the end user draws.
func TestSessionStartHelpNamesPersonalMemoryEncrypted4635(t *testing.T) {
	c := newCmdAgentSessionStart(cmdutil.NewFactory())
	flat := strings.Join(strings.Fields(c.Long), " ")
	for _, want := range []string{"PERSONAL_MEMORY_ENCRYPTED", "encrypted personal memory", "only its owner opens it"} {
		if !strings.Contains(flat, want) {
			t.Errorf("agent session start does not say %q:\n%s", want, c.Long)
		}
	}
}
