package cmd

import (
	"strings"
	"testing"
)

// Any member may remove themselves, except the org's last OWNER (cli#4018, hadron-server#6857/#7226,
// cor:dmo:040:03 "Who may leave"). The help says both cases and who the server does not let use that door: it is
// read from the merged rule (resolvers.mutation.org.ts mayLeaveOnOwn, personAsThemselves.ts), not from the issue.
func TestOrgMemberRmHelpSelfRemoval4018(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"org", "member", "rm", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	// Rewrapping the help must not break the pins.
	help := strings.Join(strings.Fields(out.String()), " ")
	for name, want := range map[string]string{
		"any member may remove themselves": "Any member may remove themselves, whatever their role, except the org's last OWNER, which the server refuses (exit 5).",
		"someone else still needs a role":  "Removing someone else needs ADMIN or OWNER in the org;",
		"the self door is for a person":    "Removing yourself needs you to be signed in as yourself and a current member of the org.",
		"callers it is closed to":          "A worker session, an impersonation session, an App key or an App run is not you:",
		"they are judged as any caller":    "it is judged like any other caller, so it needs ADMIN or OWNER in the org to remove any member, and OWNER (or platform admin) to remove an OWNER.",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("%s: help lacks %q:\n%s", name, want, out.String())
		}
	}
	// cli#4245: the old ending, read alone, suggested an ADMIN may remove an OWNER.
	if strings.Contains(help, "whichever member it removes") {
		t.Errorf("the help still ends on \"whichever member it removes\":\n%s", out.String())
	}
	// cli#4225: an App key has no user of its own, so no sentence may say a caller removes "its own user".
	if strings.Contains(help, "its own user") {
		t.Errorf("the help still says a caller removes its own user (an App key has none):\n%s", out.String())
	}
	// The old line promised only "You may remove yourself", which says nothing of a plain member.
	if strings.Contains(help, "You may remove yourself.") {
		t.Errorf("the old self-removal sentence is still in the help:\n%s", out.String())
	}
}

// A plain member removing themselves gets the server's success, and the last OWNER the server's refusal, both passed
// through unchanged: the CLI adds no client-side role check (OrgOwnerRoleForbiddenGuidance's own comment) and sends the
// refs as typed. These pass on main; they pin the behaviour the help now promises.
func TestOrgMemberRmSelfPassesTheServersAnswerThrough4018(t *testing.T) {
	t.Run("a member removes themselves and the server's success is reported", func(t *testing.T) {
		r := exec1344(t, map[string]string{"RemoveOrgMember": `{"data":{"removeOrgMember":true}}`}, "RemoveOrgMember",
			"org", "member", "rm", "acme.com", "--user", "me@acme.com", "--yes")
		if r.err != nil {
			t.Fatalf("a member removing themselves: %v", r.err)
		}
		if string(r.vars["orgRef"]) != `"acme.com"` || string(r.vars["userRef"]) != `"me@acme.com"` {
			t.Errorf("the refs were not sent as typed: %v", r.vars)
		}
	})
	t.Run("the last owner is refused with the server's own message and its conflict exit", func(t *testing.T) {
		refused := map[string]string{"RemoveOrgMember": `{"data":null,"errors":[{"message":"Cannot remove the last owner of an organization","extensions":{"code":"CONFLICT"}}]}`}
		r := exec1344(t, refused, "RemoveOrgMember", "org", "member", "rm", "acme.com", "--user", "me@acme.com", "--yes")
		if r.err == nil || exitCodeFor(r.err) != 5 {
			t.Fatalf("want exit 5, got %v", r.err)
		}
		if !strings.Contains(r.err.Error(), "Cannot remove the last owner of an organization") {
			t.Errorf("the server's message was lost: %v", r.err)
		}
		if strings.Contains(r.err.Error(), "needs ADMIN or OWNER") {
			t.Errorf("a conflict must not get the role guidance (#3970 gives it to FORBIDDEN only): %v", r.err)
		}
	})
}
