package cmd

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// migratePathMaxRunes bounds a local path in the copy notice. The paths come
// from this machine's disk, not a server, so the 256-rune table-cell cap would
// only cut a deep path short; the bound is still there for a path no one
// should print whole.
const migratePathMaxRunes = 4096

// migrateFromHadron runs the first-run copy of hadron's config and state
// (hadron-cli#4130) and says on errOut what it copied and what it left out.
// stdout is never written, so --json output stays clean. A failed copy is an
// exit-1 error and the command must not run: it could create amalit's
// directory empty and leave the old settings behind for good.
func migrateFromHadron(migrate func() ([]config.Moved, error), errOut io.Writer) error {
	moved, err := migrate()
	path := func(p string) string { return output.SafeLine(p, migratePathMaxRunes) }
	for _, m := range moved {
		_, _ = fmt.Fprintf(errOut, "amalit: copied hadron's %s from %s to %s (hadron-cli#4130); hadron's copy is left as it was\n", m.What, path(m.From), path(m.To))
		for _, s := range m.Skipped {
			_, _ = fmt.Fprintf(errOut, "amalit: not copied, %s: %s; copy or re-create it in %s if you need it\n", s.Reason, path(filepath.Join(m.From, s.Path)), path(m.To))
		}
	}
	if err != nil {
		return exitcode.Newf(exitcode.Error, "%v. Nothing was run; fix the cause and run the command again, or create the amalit directory yourself to skip the copy", err)
	}
	return nil
}
