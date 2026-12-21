package gentoolsmanifest

import (
	"slices"
	"testing"
)

// cli#4250: the server renames its tools from hadron_* to amalit_* one name at
// a time (amalit-server#4534 step 4), so both prefixes sit in one source tree.
// Every extractor reads either: server.tool(, offTeamTool and RunToolDef.
func TestGeneratorReadsBothToolPrefixes4250(t *testing.T) {
	root := t.TempDir()
	write(t, root, "src/mcp/server.ts", "server.tool(\n  'amalit_get_node',\n  'd', {}, h);\nserver.tool('hadron_not_yet_renamed', 'd', {}, h);\n")
	write(t, root, "src/mcp/teamTools.ts", "const off = offTeamTool(server);\nserver.tool('amalit_kept', 'd', {}, h);\noff('amalit_gone', 'd', {}, h);\noff(\n  'amalit_gone_multiline',\n  'd', {}, h);\noffTeamTool(server)('amalit_gone_direct', 'd', {}, h);\n")
	write(t, root, "src/lib/runner/tools/read.ts", "export const t = { name: 'amalit_read_node' };\nexport const u = { name: 'hadron_run_task' };\n")

	want := []string{"amalit_get_node", "amalit_kept", "amalit_read_node", "hadron_not_yet_renamed", "hadron_run_task"}
	if got := generate(t, root); !slices.Equal(got, want) {
		t.Errorf("manifest = %v, want %v", got, want)
	}
	disabled := disabledSet(t, root)
	for _, n := range []string{"amalit_gone", "amalit_gone_multiline", "amalit_gone_direct"} {
		if !disabled[n] {
			t.Errorf("%s not read as disabled: %v", n, disabled)
		}
	}
}
