package cmdutil

import (
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// The guard refuses an email and a handle written with "@", and lets an ID, a
// handle and a URN through (hadron-internal#117, cor:api:140:00).
func TestRefuseEmailUserRef(t *testing.T) {
	refuse := []string{"ada@acme.com", "  Ada@Acme.com ", "@ada", "a@b"}
	accept := []string{"", "ada", "01a2921fd50b7af99601aa3a449d6b61", "hrn:user:ada", "HRN:user:ada", "urn:user:ada", "  hrn:user:a@b "}
	for _, ref := range refuse {
		err := RefuseEmailUserRef(ref)
		if err == nil || exitcode.FromError(err) != exitcode.Usage {
			t.Errorf("%q: want a usage error, got %v", ref, err)
		}
	}
	for _, ref := range accept {
		if err := RefuseEmailUserRef(ref); err != nil {
			t.Errorf("%q: want accepted, got %v", ref, err)
		}
	}
}
