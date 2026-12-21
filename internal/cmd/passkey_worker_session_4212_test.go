package cmd

import (
	"testing"
)

// cli#4212 (QA of #4201, ruling QTL = carry): the passkey-confirmed doors send the bound worktree's session, so the
// server answers a worker PASSKEY_CONFIRMATION_UNAVAILABLE / WORKER_SESSION (nothing staged) instead of seeing the
// holder and staging a request for them. Outside a worktree the call is the person's, unchanged.
func TestPasskeyDoorsCarryTheBoundWorkerSession4212(t *testing.T) {
	for _, bound := range []bool{true, false} {
		for _, d := range confirmDoors3936 {
			name := d.name + " unbound"
			if bound {
				name = d.name + " bound"
			}
			t.Run(name, func(t *testing.T) {
				if bound {
					writeTeamBinding(t)
				} else {
					teamGitDir(t)
				}
				srv, calls := attnServer(t, map[string]string{d.op: staged3936(d.field)})
				if bound {
					setTeamBindingServer(t, srv.URL)
				}
				f, _ := testFactory(t)
				root := NewRootCmd(f)
				root.SetArgs(append(append([]string{}, d.args...), "--server", srv.URL))
				_ = root.Execute()
				want := ""
				if bound {
					want = "s-new"
				}
				seen := false
				for _, c := range *calls {
					if c.Op == d.op {
						seen = true
						if c.Session != want {
							t.Errorf("%s session=%q want %q", d.op, c.Session, want)
						}
					}
				}
				if !seen {
					t.Fatalf("no %s request", d.op)
				}
			})
		}
	}
}

// A lower-risk call at the same doors (cli#4212 acceptance 3): a MEMBER role is no passkey act, and the server judges
// a worker session as its holder there, so the bound worktree carries the session on it too and it is answered as before.
func TestMemberRoleDoorsStillWorkForABoundWorker4212(t *testing.T) {
	writeTeamBinding(t)
	srv, calls := attnServer(t, map[string]string{"AddOrgMember": `{"errors":[{"message":"x","path":["addOrgMember"],"extensions":{"code":"CONFLICT"}}]}`})
	setTeamBindingServer(t, srv.URL)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"org", "member", "add", "acme.com", "--user", "alice@acme.com", "--role", "MEMBER", "--server", srv.URL})
	_ = root.Execute()
	for _, c := range *calls {
		if c.Op == "AddOrgMember" && c.Session != "s-new" {
			t.Errorf("session=%q", c.Session)
		}
	}
}
