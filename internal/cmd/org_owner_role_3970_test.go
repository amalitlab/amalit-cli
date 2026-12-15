package cmd

import (
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3970: the four org doors that cor:dmo:040:03 / :04 govern report the
// owner-role refusal as a rule, and their help says who may give the owner role.

const ownerRoleRule = "giving the OWNER role, or changing or removing an OWNER, needs OWNER (or a platform admin)"

// The four doors and the operation each one sends.
var ownerRoleDoors = []struct {
	name string
	op   string
	args []string
}{
	{"member add", "AddOrgMember", []string{"org", "member", "add", "org1", "--user", "usr1", "--role", "OWNER"}},
	{"member set-role to OWNER", "UpdateOrgMember", []string{"org", "member", "set-role", "org1", "--user", "usr1", "--role", "OWNER"}},
	{"member set-role of an OWNER to ADMIN", "UpdateOrgMember", []string{"org", "member", "set-role", "org1", "--user", "usr1", "--role", "ADMIN"}},
	{"member rm", "RemoveOrgMember", []string{"org", "member", "rm", "org1", "--user", "usr1", "--yes"}},
	{"invite create --role OWNER", "CreateUserInvitation", []string{"org", "invite", "create", "a@b.com", "--org", "org1", "--role", "OWNER"}},
}

func runOwnerRoleDoor(t *testing.T, args []string, op, resp string) (error, string) {
	t.Helper()
	gql, _ := captureGraphQL(t, map[string]string{op: resp})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{}, args...), "--server", gql.URL))
	err := root.Execute()
	return err, out.String()
}

func TestOrgOwnerRoleForbiddenStatesTheRule3970(t *testing.T) {
	forbidden := `{"data":null,"errors":[{"message":"Forbidden","extensions":{"code":"FORBIDDEN"}}]}`
	for _, door := range ownerRoleDoors {
		t.Run(door.name, func(t *testing.T) {
			err, out := runOwnerRoleDoor(t, door.args, door.op, forbidden)
			if err == nil {
				t.Fatalf("expected a refusal, got success: %s", out)
			}
			if got := exitcode.FromError(err); got != exitcode.Forbidden {
				t.Errorf("exit = %d, want %d (Forbidden): %v", got, exitcode.Forbidden, err)
			}
			if !strings.Contains(err.Error(), ownerRoleRule) {
				t.Errorf("message lacks the rule %q: %v", ownerRoleRule, err)
			}
			if strings.Contains(strings.ToLower(err.Error()), "target") || strings.Contains(err.Error(), "is an owner") {
				t.Errorf("message must not say anything about the target: %v", err)
			}
			if strings.Contains(out, "✓") {
				t.Errorf("a refusal printed a success line: %q", out)
			}
		})
	}
}

func TestOrgOwnerRoleMCPOnlyKeepsItsMessage3970(t *testing.T) {
	mcpOnly := `{"data":null,"errors":[{"message":"This OAuth credential is limited to the MCP surface","extensions":{"code":"FORBIDDEN"}}]}`
	for _, door := range ownerRoleDoors {
		t.Run(door.name, func(t *testing.T) {
			err, _ := runOwnerRoleDoor(t, door.args, door.op, mcpOnly)
			if err == nil {
				t.Fatal("expected a refusal")
			}
			if got := exitcode.FromError(err); got != exitcode.AuthRequired {
				t.Errorf("exit = %d, want %d (AuthRequired): %v", got, exitcode.AuthRequired, err)
			}
			if strings.Contains(err.Error(), ownerRoleRule) {
				t.Errorf("the owner-role rule is no remedy for an MCP-only key: %v", err)
			}
		})
	}
}

func TestOrgOwnerRoleOtherRefusalsKeepTheirMessages3970(t *testing.T) {
	for code, want := range map[string]int{"CONFLICT": exitcode.Conflict, "NOT_FOUND": exitcode.NotFound} {
		resp := `{"data":null,"errors":[{"message":"the server sentence","extensions":{"code":"` + code + `"}}]}`
		for _, door := range ownerRoleDoors {
			t.Run(code+" "+door.name, func(t *testing.T) {
				err, _ := runOwnerRoleDoor(t, door.args, door.op, resp)
				if err == nil {
					t.Fatal("expected a refusal")
				}
				if got := exitcode.FromError(err); got != want {
					t.Errorf("exit = %d, want %d: %v", got, want, err)
				}
				if strings.Contains(err.Error(), ownerRoleRule) {
					t.Errorf("%s must not carry the owner-role rule: %v", code, err)
				}
			})
		}
	}
}

func TestOrgOwnerRoleHelpSaysWhoMayGiveIt3970(t *testing.T) {
	for _, path := range [][]string{
		{"org", "member"}, {"org", "member", "add"}, {"org", "member", "set-role"},
		{"org", "member", "rm"}, {"org", "invite", "create"}, {"org", "invite", "accept"},
	} {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs(append(append([]string{}, path...), "--help"))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		help := strings.Join(strings.Fields(out.String()), " ")
		name := strings.Join(path, " ")
		for _, stale := range []string{"an ADMIN may add an OWNER", "an ADMIN may invite an OWNER", "an ADMIN may promote to or demote from OWNER"} {
			if strings.Contains(help, stale) {
				t.Errorf("%s: help still says %q", name, stale)
			}
		}
		if !strings.Contains(help, "OWNER") || !strings.Contains(help, "platform admin") {
			t.Errorf("%s: help does not say who may give or change the OWNER role:\n%s", name, out.String())
		}
	}
}
