package spec

import (
	"slices"
	"strings"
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

// cli#4266 F8: listed is the oracle of the manifest tests, so it has its own.
func TestListed(t *testing.T) {
	set := map[string]bool{"hadron_old": true, "amalit_new": true}
	for name, want := range map[string]bool{
		"hadron_old": true, "amalit_old": true,
		"hadron_new": true, "amalit_new": true,
		"hadron_other": false, "amalit_other": false,
		"old": false, "new": false, "": false,
	} {
		if got := listed(set, name); got != want {
			t.Errorf("listed(%q) = %v, want %v", name, got, want)
		}
	}
}

// cli#4266: a tool registered under both prefixes is one tool in the report.
func TestToolCount(t *testing.T) {
	set := map[string]bool{"hadron_both": true, "amalit_both": true, "hadron_old": true, "amalit_new": true}
	if got := toolCount(set); got != 3 {
		t.Errorf("toolCount = %d, want 3", got)
	}
	if got := cleanReport(set, 0); !strings.Contains(got, "checked against 3 registered tools)") {
		t.Errorf("report = %q, want a count of 3", got)
	}
}
