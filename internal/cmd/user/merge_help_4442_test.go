package user

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
)

// The merge help says who may execute a merge as the server decides it (amalit-server#8310, cor:api:010:02): only
// whoever started the consent, and no platform role. It must not say a platform or organization role authorizes it.
func TestMergeHelpSaysOnlyTheStarterExecutes4442(t *testing.T) {
	// Help is wrapped at 80 columns; compare on single-spaced text.
	long := strings.Join(strings.Fields(newCmdMerge(&cmdutil.Factory{}).Long), " ")
	for _, want := range []string{
		"Only the person who started the merge consent can execute the merge",
		"once both accounts have approved",
		"A caller without that approved proof gets MERGE_CONSENT_REQUIRED",
		"No platform role is needed to start or to execute",
	} {
		if !strings.Contains(long, want) {
			t.Errorf("merge help does not say %q", want)
		}
	}
	for _, stale := range []string{"platform ADMIN/OWNER", "organization ADMIN/OWNER", "you administer"} {
		if strings.Contains(long, stale) {
			t.Errorf("merge help still says %q, which no longer describes who may execute", stale)
		}
	}
}
