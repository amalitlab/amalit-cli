package build

import (
	"runtime/debug"
	"testing"
)

// cli#4625: what the CLI shows as its version, derived from the stamp and the
// binary's build info.

func fakeInfo(path, version, sum string, settings ...debug.BuildSetting) func() (*debug.BuildInfo, bool) {
	return func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Path: path, Version: version, Sum: sum}, Settings: settings}, true
	}
}

func TestDisplay4625(t *testing.T) {
	rev := debug.BuildSetting{Key: "vcs.revision", Value: "0123456789abcdef"}
	tm := debug.BuildSetting{Key: "vcs.time", Value: "2026-12-29T10:15:00Z"}
	for _, tc := range []struct {
		name                           string
		version, commit, date, channel string
		read                           func() (*debug.BuildInfo, bool)
		want                           Info
		line                           string
	}{
		{"go install of a release", "dev", "none", "unknown", "", fakeInfo(ModulePath, "v2.3.0", "h1:abc"),
			Info{"2.3.0", "none", "unknown", SourceGoInstall}, "2.3.0 (none, unknown, go install)"},
		{"go install with vcs settings", "dev", "none", "unknown", "", fakeInfo(ModulePath, "v2.3.0", "h1:abc", rev, tm),
			Info{"2.3.0", "0123456", "2026-12-29", SourceGoInstall}, "2.3.0 (0123456, 2026-12-29, go install)"},
		{"checkout build with a vcs pseudo-version and no sum", "dev", "none", "unknown", "", fakeInfo(ModulePath, "v2.3.1-0.20261229101500-abcdef012345+dirty", ""),
			Info{"dev", "none", "unknown", SourceDev}, "dev (none, unknown)"},
		{"devel with a sum", "dev", "none", "unknown", "", fakeInfo(ModulePath, "(devel)", "h1:abc"),
			Info{"dev", "none", "unknown", SourceDev}, "dev (none, unknown)"},
		{"empty version with a sum", "dev", "none", "unknown", "", fakeInfo(ModulePath, "", "h1:abc"),
			Info{"dev", "none", "unknown", SourceDev}, "dev (none, unknown)"},
		{"another module", "dev", "none", "unknown", "", fakeInfo("example.com/other", "v2.3.0", "h1:abc"),
			Info{"dev", "none", "unknown", SourceDev}, "dev (none, unknown)"},
		{"no build info", "dev", "none", "unknown", "", func() (*debug.BuildInfo, bool) { return nil, false },
			Info{"dev", "none", "unknown", SourceDev}, "dev (none, unknown)"},
		{"pseudo-version of a go install is shown as given", "dev", "none", "unknown", "", fakeInfo(ModulePath, "v2.3.1-0.20261229101500-abcdef012345", "h1:abc"),
			Info{"2.3.1-0.20261229101500-abcdef012345", "none", "unknown", SourceGoInstall}, "2.3.1-0.20261229101500-abcdef012345 (none, unknown, go install)"},
		{"release channel", "2.3.0", "2d03102", "2026-12-29", "release", fakeInfo(ModulePath, "v9.9.9", "h1:abc"),
			Info{"2.3.0", "2d03102", "2026-12-29", SourceRelease}, "2.3.0 (2d03102, 2026-12-29)"},
		{"make build with a plain version", "2.3.0", "2d03102", "2026-12-29", "", fakeInfo(ModulePath, "(devel)", ""),
			Info{"2.3.0", "2d03102", "2026-12-29", SourceBuild}, "2.3.0 (2d03102, 2026-12-29)"},
	} {
		got := display(tc.version, tc.commit, tc.date, tc.channel, tc.read)
		if got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
		if got.Line() != tc.line {
			t.Errorf("%s: line %q, want %q", tc.name, got.Line(), tc.line)
		}
	}
}

// The raw stamp is not touched: upgrade's detection keys on it.
func TestDisplayLeavesTheStampAlone4625(t *testing.T) {
	_ = Display()
	if Version != "dev" || Channel != "" {
		t.Fatalf("Version %q Channel %q: Display must derive, never write", Version, Channel)
	}
}
