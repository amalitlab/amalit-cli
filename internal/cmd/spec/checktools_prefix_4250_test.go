package spec

import (
	"slices"
	"testing"
)

// cli#4250: a tool registered under either prefix is cited correctly under
// both, because the server keeps hadron_* callable after the rename.
func TestCheckToolFieldEitherPrefix4250(t *testing.T) {
	registered := map[string]bool{"hadron_old_only": true, "amalit_new_only": true}
	ignored := map[string]bool{"hadron_token": true, "hadron_chatbot": true}
	body := "hadron_old_only amalit_old_only hadron_new_only amalit_new_only\n" +
		"the amalit_token cookie, the amalit_chatbot_* family\n" +
		"amalit_bogus_tool and hadron_bogus_tool"

	var got []string
	for _, f := range checkToolField("cor:api:010:01", "content", body, registered, ignored) {
		got = append(got, f.Token)
	}
	// A name absent under both prefixes still fails, reported as written.
	if want := []string{"amalit_bogus_tool", "hadron_bogus_tool"}; !slices.Equal(got, want) {
		t.Errorf("findings = %v, want %v", got, want)
	}
}
