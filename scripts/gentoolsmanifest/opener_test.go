package gentoolsmanifest

import (
	"slices"
	"testing"
)

// cli#4266 F10: the registered name is the first argument of server.tool(. A
// quoted tool name anywhere else, such as in a description, is not one.
func TestGeneratorReadsOnlyTheFirstArgument(t *testing.T) {
	root := fixture(t)
	write(t, root, "src/mcp/server.ts", `server.tool('hadron_one_line', 'd', {}, h); // see below
  'hadron_in_a_following_line',
server.tool('hadron_with_description', "use 'hadron_in_the_same_line'", {}, h);
server.tool(TOOL_NAME, 'd', {}, h);
  'hadron_after_a_constant',
server.tool(
  TOOL_NAME, "not 'hadron_in_an_argument_line'", {}, h);
`)

	got := generate(t, root)
	for _, n := range []string{"hadron_one_line", "hadron_with_description"} {
		if !slices.Contains(got, n) {
			t.Errorf("registered tool %s missing: %v", n, got)
		}
	}
	for _, n := range []string{"hadron_in_a_following_line", "hadron_in_the_same_line", "hadron_after_a_constant", "hadron_in_an_argument_line"} {
		if slices.Contains(got, n) {
			t.Errorf("%s is quoted text, not a registration: %v", n, got)
		}
	}
}

// Every opener layout that names a tool stays readable.
func TestGeneratorOpenerLayouts(t *testing.T) {
	root := fixture(t)
	write(t, root, "src/mcp/server.ts", "server.tool('hadron_two_a', 'd', {}, h); server.tool('hadron_two_b', 'd', {}, h);\n"+
		"server.tool( // gated\n  'hadron_after_comment_opener',\n  'd', {}, h);\n"+
		"server.tool(/* name */ 'hadron_inline_comment', 'd', {}, h);\n"+
		"server.tool(\r\n\t\"hadron_crlf\",\r\n  'd', {}, h);\r\n")

	got := generate(t, root)
	for _, n := range []string{"hadron_two_a", "hadron_two_b", "hadron_after_comment_opener", "hadron_inline_comment", "hadron_crlf"} {
		if !slices.Contains(got, n) {
			t.Errorf("registered tool %s missing: %v", n, got)
		}
	}
}

// A name the disabled-tool switch lists is subtracted even when a
// server.tool( call names it too (cli#1511).
func TestDisabledNameIsSubtractedFromARegistration(t *testing.T) {
	root := fixture(t)
	write(t, root, "src/mcp/server.ts", "const off = offTeamTool(server);\nserver.tool('hadron_both', 'd', {}, h);\noff('hadron_both', 'd', {}, h);\n")
	if got := generate(t, root); slices.Contains(got, "hadron_both") {
		t.Errorf("disabled tool is listed: %v", got)
	}
}
