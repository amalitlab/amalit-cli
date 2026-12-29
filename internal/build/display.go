package build

import (
	"runtime/debug"
	"strings"
)

// ModulePath is this module's path, as a go install records it in the build
// info's Main.Path.
const ModulePath = "github.com/amalitlab/amalit-cli/v2"

// Sources of a displayed version, as `amalit version --json` names them.
const (
	SourceRelease   = "release"
	SourceBuild     = "build"
	SourceGoInstall = "go-install"
	SourceDev       = "dev"
)

// Info is what the CLI shows as its version (cli#4625). Version stays the raw
// stamp (it decides how `amalit upgrade` detects the install); only what is
// shown is derived here.
type Info struct {
	Version string
	Commit  string
	Date    string
	Source  string
}

// Display derives the shown version from the stamp and the running binary's
// build info.
func Display() Info {
	return display(Version, Commit, Date, Channel, debug.ReadBuildInfo)
}

// display is Display over injected values, so a test fakes the build info.
//
// A go install from the module proxy is unstamped (dev) but records the
// module's checksum and version. A build from a checkout records no checksum
// even when Go (1.24 and later) stamps a VCS pseudo-version into Main.Version,
// so the checksum, the signal `amalit upgrade` already detects a go install by,
// is what keeps every checkout build at dev.
func display(version, commit, date, channel string, read func() (*debug.BuildInfo, bool)) Info {
	switch {
	case channel == "release":
		return Info{version, commit, date, SourceRelease}
	case version != "dev":
		return Info{version, commit, date, SourceBuild}
	}
	bi, ok := read()
	if ok && bi != nil && bi.Main.Path == ModulePath && bi.Main.Sum != "" &&
		bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		info := Info{Version: strings.TrimPrefix(bi.Main.Version, "v"), Commit: "none", Date: "unknown", Source: SourceGoInstall}
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				if len(s.Value) >= 7 {
					info.Commit = s.Value[:7]
				}
			case "vcs.time":
				if d, _, found := strings.Cut(s.Value, "T"); found && d != "" {
					info.Date = d
				}
			}
		}
		return info
	}
	return Info{"dev", commit, date, SourceDev}
}

// Line is the one-line form: `2.3.0 (none, unknown, go install)`, or for any
// other source `2.3.0 (2d03102, 2026-12-29)`, byte for byte as before.
func (i Info) Line() string {
	if i.Source == SourceGoInstall {
		return i.Version + " (" + i.Commit + ", " + i.Date + ", go install)"
	}
	return i.Version + " (" + i.Commit + ", " + i.Date + ")"
}
