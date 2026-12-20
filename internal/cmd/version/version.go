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
	Go      string `json:"go"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

func NewCmdVersion(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show the amalit CLI version",
		Long: `Print this CLI's version, the commit it was built from and the build date,
for example:

  amalit 0.29.0 (1234567, 2026-10-29)

The numbers are those of your build, not these. A build made from source
without the release stamp prints 'amalit dev (none, unknown)'.

'amalit -v' and 'amalit --version' print the same line. --json adds the Go
version, operating system and architecture. Needs no network or sign-in.

The server's version is a different number: see 'amalit server-info'. To
update the CLI, run 'amalit upgrade': it shows the latest release and prints
the steps for how this copy was installed (Homebrew, go install or a
release archive). Releases: https://github.com/amalitlab/amalit-cli/releases.`,
		Example: `  amalit version
  amalit version --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dto := versionDTO{
				Version: build.Version,
				Commit:  build.Commit,
				Date:    build.Date,
				Go:      runtime.Version(),
				OS:      runtime.GOOS,
				Arch:    runtime.GOARCH,
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "amalit %s (%s, %s)\n", dto.Version, dto.Commit, dto.Date)
				return err
			})
		},
	}
}
