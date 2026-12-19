package cmd

import (
	"strings"
	"testing"
)

// hadron-cli#4037 item 3, cor:agt:070:04: a successful host:operate grant ends
// the key's MCP access for good, so say so once on stderr. stdout and --json
// are unchanged; a grant of any other scope and a refused grant print none.
const mcpNotice4037 = "note: this key can no longer use MCP tools, also after a revoke. Use a separate App key for MCP.\n"

func TestHostOperateGrantNoticeOnStderr4037(t *testing.T) {
	grantOK := `{"data":{"grantAppKeyScope":{"id":"key_1","appId":"capp1","label":"orca1","revokedAt":null,` +
		`"scopes":[{"scope":"host:operate","hostId":"orca1","grantedAt":"2026-10-14T00:00:00Z","grantedBy":"u1"}]}}}`
	otherOK := `{"data":{"grantAppKeyScope":{"id":"key_1","appId":"capp1","label":"orca1","revokedAt":null,` +
		`"scopes":[{"scope":"attention:deliver","hostId":null,"grantedAt":"2026-10-14T00:00:00Z","grantedBy":"u1"}]}}}`
	refused := `{"errors":[{"message":"no such host","extensions":{"code":"HOST_NOT_FOUND"}}],"data":null}`
	for _, c := range []struct {
		name, body string
		args       []string
		notice     bool
	}{
		{"host:operate", grantOK, []string{"grant", "key_1", "host:operate", "--host-id", "orca1"}, true},
		{"other scope", otherOK, []string{"grant", "key_1", "attention:deliver"}, false},
		{"refused", refused, []string{"grant", "key_1", "host:operate", "--host-id", "orca1"}, false},
	} {
		for _, jsonMode := range []bool{false, true} {
			t.Run(c.name+"/json="+map[bool]string{false: "false", true: "true"}[jsonMode], func(t *testing.T) {
				srv, _ := keyServer(t, 200, c.body)
				args := c.args
				if jsonMode {
					args = append(append([]string{}, args...), "--json")
				}
				r := runKeyScope2492(t, srv, args...)
				if c.notice {
					if r.err != nil {
						t.Fatalf("grant failed: %v", r.err)
					}
					if r.errOut != mcpNotice4037 {
						t.Errorf("stderr = %q, want exactly %q", r.errOut, mcpNotice4037)
					}
				} else if strings.Contains(r.errOut, "MCP") {
					t.Errorf("no notice expected, stderr = %q", r.errOut)
				}
				if strings.Contains(r.out, "MCP") {
					t.Errorf("stdout must not carry the notice: %q", r.out)
				}
			})
		}
	}
}
