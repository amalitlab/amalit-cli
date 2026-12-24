package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// cli#4414: the refresh brought accountLabel (hadron-server#7987) onto SessionInput and
// ResumeSessionInput. The CLI does not set it yet (gap #4387), and a refreshed input
// field does not inherit omitempty, so without the annotation every session start and
// resume would put "accountLabel": null on the wire, which a server without #7987
// refuses as an unknown input field.
func TestSessionInputsOmitUnsetAccountLabel4414(t *testing.T) {
	for name, in := range map[string]any{
		"SessionInput":       gen.SessionInput{},
		"ResumeSessionInput": gen.ResumeSessionInput{},
	} {
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "accountLabel") {
			t.Errorf("%s sends accountLabel when unset: %s", name, b)
		}
	}
}
