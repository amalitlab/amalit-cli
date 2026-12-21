package cmd

import (
	"context"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4212 (QA of #4201; ruling QTL, Holger 2026-12-21: "the session is carried on those doors, a worker session is
// refused UNAVAILABLE exit 8"): the passkey-confirmed doors send the bound worktree's session, so the server answers a
// worker PASSKEY_CONFIRMATION_UNAVAILABLE / WORKER_SESSION (nothing staged) instead of seeing the holder and staging a
// request for them. Outside a worktree the call is the person's, unchanged. Rendering the refusal (exit 8) is #4201's.

// runDoor4212 runs one door from a bound (or unbound) worktree and returns the calls, stderr and the error.
func runDoor4212(t *testing.T, bound bool, answer, op string, args []string) (*[]attnCall, string, error) {
	t.Helper()
	if bound {
		writeTeamBinding(t)
	} else {
		teamGitDir(t)
	}
	srv, calls := attnServer(t, map[string]string{op: answer})
	if bound {
		setTeamBindingServer(t, srv.URL)
	}
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{}, args...), "--server", srv.URL))
	err := root.Execute()
	return calls, f.IOStreams.ErrOut.(*strings.Builder).String(), err
}

func sessionOf4212(t *testing.T, calls *[]attnCall, op string) string {
	t.Helper()
	for _, c := range *calls {
		if c.Op == op {
			return c.Session
		}
	}
	t.Fatalf("no %s request was sent (the command refused first): %v", op, opsOf(*calls))
	return ""
}

func TestPasskeyDoorsCarryTheBoundWorkerSession4212(t *testing.T) {
	for _, bound := range []bool{true, false} {
		for _, d := range confirmDoors3936 {
			name := d.name + " unbound"
			if bound {
				name = d.name + " bound"
			}
			t.Run(name, func(t *testing.T) {
				calls, errOut, _ := runDoor4212(t, bound, staged3936(d.field), d.op, d.args)
				want := ""
				if bound {
					want = "s-new"
				}
				if got := sessionOf4212(t, calls, d.op); got != want {
					t.Errorf("%s session=%q want %q", d.op, got, want)
				}
				// Outside a worktree these person-level doors print nothing about worktrees: they are no team writes.
				if !bound && strings.Contains(errOut, "worktree") {
					t.Errorf("unexpected worktree note: %q", errOut)
				}
			})
		}
	}
}

// The doors belong to no App: --app naming another App than the bound one must not drop the session (that holder
// would again be staged a request).
func TestPasskeyDoorsCarrySessionWhateverAppIsNamed4212(t *testing.T) {
	d := confirmDoors3936[0]
	calls, _, _ := runDoor4212(t, true, staged3936(d.field), d.op, append(append([]string{}, d.args...), "--app", "capp200000000000000000000"))
	if got := sessionOf4212(t, calls, d.op); got != "s-new" {
		t.Errorf("session=%q want s-new", got)
	}
}

// A worker-session refusal from the server: the command fails, offers no link and stages nothing.
func TestPasskeyDoorWorkerSessionRefusalOffersNoLink4212(t *testing.T) {
	d := confirmDoors3936[0]
	answer := refusal3936(d.field, "PASSKEY_CONFIRMATION_UNAVAILABLE", `,"reason":"WORKER_SESSION"`)
	calls, _, err := runDoor4212(t, true, answer, d.op, d.args)
	if err == nil || strings.Contains(err.Error(), "link:") || strings.Contains(err.Error(), confirmURL3936) {
		t.Fatalf("a refusal with no link: %v", err)
	}
	if sessionOf4212(t, calls, d.op) != "s-new" || len(*calls) != 1 {
		t.Errorf("one call, with the session: %v", opsOf(*calls))
	}
}

// Acceptance 3: a role below OWNER is no passkey act, and the server judges the worker session as its holder there
// (hadron-server requireOrgRole reads ctx.userId). The bound worktree carries the session on these calls too, and the
// call reaches the server: the stub's CONFLICT comes back as the server's answer, not as a CLI usage refusal.
func TestLowerRiskRoleCallsReachTheServerWithTheSession4212(t *testing.T) {
	for _, d := range []struct {
		name, op, field string
		args            []string
	}{
		{"member add READER", "AddOrgMember", "addOrgMember", []string{"org", "member", "add", "acme.com", "--user", "alice@acme.com", "--role", "READER"}},
		{"member set-role READER", "UpdateOrgMember", "updateOrgMember", []string{"org", "member", "set-role", "acme.com", "--user", "alice@acme.com", "--role", "READER"}},
		{"invite create READER", "CreateUserInvitation", "createUserInvitation", []string{"org", "invite", "create", "alice@acme.com", "--org", "acme.com", "--role", "READER"}},
	} {
		t.Run(d.name, func(t *testing.T) {
			calls, _, err := runDoor4212(t, true, refusal3936(d.field, "CONFLICT", ""), d.op, d.args)
			if got := sessionOf4212(t, calls, d.op); got != "s-new" {
				t.Errorf("session=%q want s-new", got)
			}
			if err == nil || exitCodeFor(err) == exitcode.Usage {
				t.Errorf("the server's answer must come back, not a usage refusal: %v", err)
			}
		})
	}
}

// From another worker's worktree the foreign-binding guard (cli#3091) covers these doors too, as it does every
// authored write: the command exits 2 with nothing sent, whatever the role. (Before #4212 they were sent as the person.)
func TestPasskeyDoorFromAForeignWorktreeSendsNothing4212(t *testing.T) {
	launcherEnv3091 = "id1::" + ownRoot3091
	t.Cleanup(func() { launcherEnv3091 = "" })
	pinLauncherEnv3091(t)
	t.Setenv(team.ForeignBindingOptInEnv, "")
	t.Cleanup(team.SetGitToplevelRunner(func(_ context.Context) (string, error) { return foreignRoot3091, nil }))
	d := confirmDoors3936[0]
	calls, _, err := runDoor4212(t, true, staged3936(d.field), d.op, d.args)
	if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "so that write was not sent") {
		t.Fatalf("want the foreign-binding usage refusal: %v", err)
	}
	if len(*calls) != 0 {
		t.Errorf("nothing may be sent: %v", opsOf(*calls))
	}
}
