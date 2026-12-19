package cmd

import (
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmd/agentic"
)

// hadron-cli#3983, cor:agt:070:04: a key ever granted host:operate calls no MCP
// tool again. Each page a reader grants or revokes from has to say so.
func TestHostOperateHelpSaysMCPAccessEnds3983(t *testing.T) {
	for _, c := range []struct {
		verb string
		want []string
	}{
		{"grant", []string{"A key that was ever granted host:operate can no longer use MCP tools, also after a revoke", "use a separate App key for MCP", "Every MCP tool call such a key makes is refused HOST_KEY_MCP_REFUSED"}},
		{"revoke", []string{"Revoking host:operate does not bring MCP access back", "a key that was ever granted it can no longer use MCP tools", "frees the key to be granted it for another host"}},
	} {
		help := flatHelp1053S2(t, "app", "key", "scope", c.verb)
		for _, want := range c.want {
			if !strings.Contains(help, want) {
				t.Errorf("app key scope %s help lacks %q", c.verb, want)
			}
		}
	}
	const agent = "a key that was ever granted host:operate can no longer use MCP tools (HOST_KEY_MCP_REFUSED), also after a revoke: use a separate App key for MCP"
	if !strings.Contains(agentic.Doc(), agent) {
		t.Errorf("agentic-usage lacks %q", agent)
	}
}

// hadron-cli#4037 item 2: the revoke page's own sentence is pinned in the
// source, so removing it from key.go cannot pass on the grant page's wording.
func TestHostOperateRevokeHelpPinsEverGranted4037(t *testing.T) {
	help := flatHelp1053S2(t, "app", "key", "scope", "revoke")
	if !strings.Contains(help, "a key that was ever granted it can no longer use MCP tools") {
		t.Errorf("revoke help lacks the ever-granted sentence:\n%s", help)
	}
}
