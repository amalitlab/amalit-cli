package cmd

import (
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/build"
)

// cli#4625: -v and --version print the same line as `amalit version`.
func TestVersionTemplateMatchesTheVersionLine4625(t *testing.T) {
	for info, want := range map[build.Info]string{
		{Version: "2.3.0", Commit: "none", Date: "unknown", Source: build.SourceGoInstall}:     "amalit 2.3.0 (none, unknown, go install)\n",
		{Version: "dev", Commit: "none", Date: "unknown", Source: build.SourceDev}:             "amalit dev (none, unknown)\n",
		{Version: "2.3.0", Commit: "2d03102", Date: "2026-12-29", Source: build.SourceRelease}: "amalit 2.3.0 (2d03102, 2026-12-29)\n",
	} {
		if got := versionTemplate(info); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
