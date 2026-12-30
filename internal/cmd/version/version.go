// Package version implements `amalit version`.
package version

import (
	"fmt"
	"io"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/build"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

type versionDTO struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
	Source  string `json:"source"`
	Go      string `json:"go"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

func NewCmdVersion(f *cmdutil.Factory) *cobra.Command {
	return NewCmdVersionWith(f, build.Display)
}

// NewCmdVersionWith is NewCmdVersion over an injected version source, so a
// test fakes the build info.
func NewCmdVersionWith(f *cmdutil.Factory, info func() build.Info) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show the amalit CLI version",
		Long: `Print this CLI's version, the commit it was built from and the build date,
for example:

  amalit 0.29.0 (1234567, 2026-10-29)
  amalit 2.3.0 (none, unknown, go install)

The numbers are those of your build, not these. A build made from a checkout
without the release stamp prints 'amalit dev (none, unknown)'; a go install
from the module proxy prints the module version, marked (…, go install).

'amalit -v' and 'amalit --version' print the same line. --json adds the Go
version, operating system and architecture, and 'source' (release, build,
go-install or dev). Needs no network or sign-in.

The server's version is a different number: see 'amalit server-info'. To
update the CLI, run 'amalit upgrade': it shows the latest release and prints
the steps for how this copy was installed (Homebrew, go install or a
release archive). Releases: https://github.com/amalitlab/amalit-cli/releases.`,
		Example: `  amalit version
  amalit version --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			shown := info()
			dto := versionDTO{
				Version: shown.Version,
				Commit:  shown.Commit,
				Date:    shown.Date,
				Source:  shown.Source,
				Go:      runtime.Version(),
				OS:      runtime.GOOS,
				Arch:    runtime.GOARCH,
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "amalit %s\n", shown.Line())
				return err
			})
		},
	}
}
