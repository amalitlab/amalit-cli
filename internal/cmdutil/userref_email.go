package cmdutil

import (
	urnlib "github.com/amalitlab/urn-lib-go"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// RefuseEmailUserRef refuses an email for a --user that is passed to the server
// as it is, on a command whose server argument takes a user's ID, handle or
// ama:user: URN only (hadron-internal#117, cor:api:140:00). The rule is the
// server's own: anything holding an "@" without a URN scheme prefix reads as an
// email, so "@handle" is refused too. The value is never repeated.
func RefuseEmailUserRef(ref string) error {
	v := strings.ToLower(strings.TrimSpace(ref))
	if !strings.Contains(v, "@") || urnlib.HasSchemePrefix(v) {
		return nil
	}
	return exitcode.Newf(exitcode.Usage,
		`--user takes a user's ID, handle or ama:user: URN: an email address (or a handle written with "@") is not accepted`)
}
