package team

import (
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
)

// cli#3803: a sweepMode the viewer may not read (null, no error) is withheld,
// not OFF, and not failed: it never stops an empty run history from reading
// "no sweep". The help must say so and must not claim the opposite.
func TestTerminalHelpWithheldSweepModeIsNotOff3803(t *testing.T) {
	pages := map[string]string{
		"team roster":     newCmdTeamRoster(cmdutil.NewFactory()).Long,
		"team worker get": newCmdWorkerGet(cmdutil.NewFactory()).Long,
	}
	for name, long := range pages {
		flat := strings.Join(strings.Fields(long), " ")
		if !strings.Contains(flat, "withheld sweepMode is not OFF") {
			t.Errorf("%s help does not say a withheld sweepMode is not OFF", name)
		}
		if !strings.Contains(flat, "empty run history") {
			t.Errorf("%s help does not say an empty run history still reads no sweep", name)
		}
	}
	roster := strings.Join(strings.Fields(pages["team roster"]), " ")
	if strings.Contains(roster, "fail or are withheld") {
		t.Error("team roster help still says the sweep read being withheld skips the rule")
	}
}
