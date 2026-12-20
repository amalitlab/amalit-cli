package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/testplatform"
)

// cli#4142: the version check also runs on the --config path, once, as one cli-version event. A test build is not
// a release build, so the answer is "skipped" and nothing is looked up.
func TestTeamHostRunWithConfigReportsTheCLIVersion4142(t *testing.T) {
	testplatform.RequireLinux(t, hostRunNeedsLinux)
	cfg := writeHostConfig(t, "")
	srv, _ := hostServerFake(t, map[string]string{"RegisterHost": hostRegistrationAnswer, "CollectHostOperations": noOps})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "host", "run", "--once", "--json", "--config", cfg, "--server", srv.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("run --once: %v", err)
	}
	if n := strings.Count(out.String(), `"kind":"cli-version"`); n != 1 {
		t.Fatalf("want exactly one cli-version event, got %d in:\n%s", n, out.String())
	}
	if !strings.Contains(out.String(), `"outcome":"skipped"`) {
		t.Errorf("a test build is not a release build, so the check is skipped:\n%s", out.String())
	}
}
