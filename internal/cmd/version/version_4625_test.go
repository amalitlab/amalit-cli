package version

import (
	"encoding/json"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/build"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

func runVersion(t *testing.T, info build.Info, asJSON bool) string {
	t.Helper()
	io, out, _ := output.Test()
	cmd := NewCmdVersionWith(&cmdutil.Factory{IOStreams: io, JSON: asJSON}, func() build.Info { return info })
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// cli#4625.
func TestVersionLinesAndSource4625(t *testing.T) {
	for _, tc := range []struct {
		info build.Info
		want string
	}{
		{build.Info{Version: "2.3.0", Commit: "none", Date: "unknown", Source: build.SourceGoInstall}, "amalit 2.3.0 (none, unknown, go install)\n"},
		{build.Info{Version: "dev", Commit: "none", Date: "unknown", Source: build.SourceDev}, "amalit dev (none, unknown)\n"},
		{build.Info{Version: "2.3.0", Commit: "2d03102", Date: "2026-12-29", Source: build.SourceRelease}, "amalit 2.3.0 (2d03102, 2026-12-29)\n"},
	} {
		if got := runVersion(t, tc.info, false); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(runVersion(t, tc.info, true)), &doc); err != nil {
			t.Fatal(err)
		}
		if doc["version"] != tc.info.Version || doc["commit"] != tc.info.Commit || doc["date"] != tc.info.Date || doc["source"] != tc.info.Source {
			t.Errorf("--json %v for %+v", doc, tc.info)
		}
		for _, k := range []string{"go", "os", "arch"} {
			if doc[k] == nil {
				t.Errorf("--json lost %q", k)
			}
		}
	}
}
