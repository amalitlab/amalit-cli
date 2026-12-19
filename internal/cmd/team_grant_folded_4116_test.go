package cmd

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/cmd/team"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#4116: the follow-ups from #4113's seats on the folded App grant names
// (WORKERS_STAFF, APP_MEMBERS through createGrant / revokeGrant, cli#3695).
// Each test names the issue item it pins.

// errOut4116 is the run's stderr, read without an unchecked type assertion (item 9).
func errOut4116(t *testing.T, run teamTaskRun) string {
	t.Helper()
	b, ok := run.Factory.IOStreams.ErrOut.(*strings.Builder)
	if !ok {
		t.Fatalf("stderr is a %T, not the test factory's *strings.Builder", run.Factory.IOStreams.ErrOut)
	}
	return b.String()
}

// runTeamTaskTTY4116 is runTeamTaskFactory on a terminal that answers answers.
func runTeamTaskTTY4116(t *testing.T, responses map[string]string, answers string, argv ...string) (teamTaskRun, *strings.Builder) {
	t.Helper()
	writeTeamBinding(t)
	srv, calls := attnServer(t, responses)
	setTeamBindingServer(t, srv.URL)
	f, out, errOut := testFactoryTTY(t, answers)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, argv...))
	err := root.Execute()
	return teamTaskRun{Factory: f, Calls: calls, Out: out, Err: err}, errOut
}

// Item 3 (spec check, cor:acl:140:05): a non-manager's folded add is refused
// GRANT_NOT_MANAGER, which the server gives alike for an unknown App and for one
// the caller does not manage. The CLI keeps the code, exits 8, and prints the
// same thing for both: nothing tells the two apart, and no App ref is echoed.
func TestGrantAddFoldedNotManagerHasNoAppTell4116(t *testing.T) {
	refusal := `{"errors":[{"message":"Only a person who manages the App can do that.","path":["createGrant"],"extensions":{"code":"GRANT_NOT_MANAGER"}}]}`
	type result struct {
		out, errOut, msg, serverCode string
		code                         int
	}
	run := func(app string) result {
		r := responses3695()
		r["TeamCreateGrant"] = refusal
		res := runTeamTaskFactory(t, r, "team", "grant", "add", "holder-ref", "APP_MEMBERS", "--holder", "agent", "--reason", "r", "--app", app)
		if res.Err == nil {
			t.Fatalf("app %s: a GRANT_NOT_MANAGER refusal succeeded", app)
		}
		var coded interface{ ServerCode() string }
		sc := ""
		if errors.As(res.Err, &coded) {
			sc = coded.ServerCode()
		}
		return result{out: res.Out.String(), errOut: errOut4116(t, res), msg: res.Err.Error(), serverCode: sc, code: exitCodeFor(res.Err)}
	}
	known := run("hrn:app:acme.com:managed-elsewhere")
	unknown := run("hrn:app:acme.com:no-such-app")
	if known.code != exitcode.Forbidden {
		t.Fatalf("exit %d, want %d (forbidden)", known.code, exitcode.Forbidden)
	}
	if known.serverCode != "GRANT_NOT_MANAGER" {
		t.Fatalf("the server's code is not kept for the --json envelope: %q (message %q)", known.serverCode, known.msg)
	}
	if known != unknown {
		t.Fatalf("an unknown App and an unmanaged one read differently:\n known   %+v\n unknown %+v", known, unknown)
	}
	for _, leak := range []string{"managed-elsewhere", "no-such-app", "unknown App", "does not exist"} {
		if strings.Contains(known.msg+known.errOut+known.out, leak) {
			t.Fatalf("the refusal says %q", leak)
		}
	}
}

// Item 3: an older server's GRANT_ACTION_UNKNOWN is the caller's to fix (exit 2);
// a holder that resolves to nothing is not found (exit 4), and createGrant is
// then never sent.
func TestGrantAddFoldedErrorMapping4116(t *testing.T) {
	for _, tc := range []struct {
		name   string
		set    func(map[string]string)
		holder string
		want   int
		create bool
	}{
		{"action unknown", func(r map[string]string) {
			r["TeamCreateGrant"] = `{"errors":[{"message":"Unknown action.","path":["createGrant"],"extensions":{"code":"GRANT_ACTION_UNKNOWN"}}]}`
		}, "worker", exitcode.Usage, true},
		{"agent not found", func(r map[string]string) {
			r["TeamGrantHolderAgent"] = `{"errors":[{"message":"Agent not found.","path":["agent"],"extensions":{"code":"AGENT_NOT_FOUND"}}]}`
		}, "agent", exitcode.NotFound, false},
		{"agent plain not found", func(r map[string]string) {
			r["TeamGrantHolderAgent"] = `{"errors":[{"message":"Not found.","path":["agent"],"extensions":{"code":"NOT_FOUND"}}]}`
		}, "agent", exitcode.NotFound, false},
		{"worker not found", func(r map[string]string) {
			r["GetWorkerIdInApp"] = `{"data":{"worker":null}}`
		}, "worker", exitcode.NotFound, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := responses3695()
			tc.set(r)
			calls, _, err := runTeamTask(t, r, "team", "grant", "add", "holder-ref", "WORKERS_STAFF", "--holder", tc.holder, "--reason", "r")
			if got := exitCodeFor(err); got != tc.want {
				t.Fatalf("exit %d, want %d (err %v)", got, tc.want, err)
			}
			if sent := len(calls3695(calls, "TeamCreateGrant")) > 0; sent != tc.create {
				t.Fatalf("createGrant sent = %v, want %v", sent, tc.create)
			}
		})
	}
}

// Item 4: rm of a folded name without --yes off a terminal is refused before
// any request, for either holder kind (the #1336 pin now covers the ticker name).
func TestGrantRmFoldedNeedsYesOffATerminal4116(t *testing.T) {
	for _, args := range [][]string{
		{"team", "grant", "rm", "holder-ref", "WORKERS_STAFF"},
		{"team", "grant", "rm", "role-agent", "APP_MEMBERS", "--holder", "agent"},
	} {
		t.Run(strings.Join(args[3:], " "), func(t *testing.T) {
			calls, _, err := runTeamTask(t, responses3695(), args...)
			if exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("err %v, want a usage refusal", err)
			}
			if len(*calls) != 0 {
				t.Fatalf("requests sent: %v", *calls)
			}
		})
	}
}

// Item 5: on a terminal the prompt names the holder kind, "from agent …".
func TestGrantRmFoldedPromptNamesTheHolderKind4116(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g1", "app.members", "AGENT", agent3695, "ACTIVE") + `]}}}`
	r["TeamRevokeGrant"] = `{"data":{"revokeGrant":` + grant3695("g1", "app.members", "AGENT", agent3695, "REVOKED") + `}}`
	run, stderr := runTeamTaskTTY4116(t, r, "y\n", "team", "grant", "rm", "role-agent", "APP_MEMBERS", "--holder", "agent")
	if run.Err != nil {
		t.Fatal(run.Err)
	}
	if want := "Revoke grant APP_MEMBERS from agent role-agent in App "; !strings.HasPrefix(stderr.String(), want) {
		t.Fatalf("prompt %q, want prefix %q", stderr.String(), want)
	}
}

// Item 6: the text output of a folded add (the receipt, and the next step on
// stderr) and of a folded rm (each revoked Grant, then the pre-fold row).
func TestGrantFoldedTextOutput4116(t *testing.T) {
	t.Run("add", func(t *testing.T) {
		run := runTeamTaskFactory(t, responses3695(), "team", "grant", "add", "holder-ref", "WORKERS_STAFF", "--reason", "staff")
		if run.Err != nil {
			t.Fatal(run.Err)
		}
		if out := run.Out.String(); !strings.Contains(out, "g-new") || !strings.Contains(out, "workers.staff") || !strings.Contains(out, "PENDING") {
			t.Fatalf("stdout %q", out)
		}
		if want := "created a pending workers.staff grant; it allows nothing until a person signs it; next: hadron team grant request-signature g-new\n"; errOut4116(t, run) != want {
			t.Fatalf("stderr %q, want %q", errOut4116(t, run), want)
		}
	})
	t.Run("rm", func(t *testing.T) {
		r := responses3695()
		r["TeamAppGrants"] = `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g1", "workers.staff", "WORKER", worker3695, "ACTIVE") + `]}}}`
		run := runTeamTaskFactory(t, r, "team", "grant", "rm", "holder-ref", "WORKERS_STAFF", "--yes")
		if run.Err != nil {
			t.Fatal(run.Err)
		}
		want := "Grant g1: workers.staff for worker " + worker3695 + " in App app1; state REVOKED; revoked 2026-12-18T00:00:00Z\n" +
			"App grant ag1 (given before the move to signed grants): WORKERS_STAFF for worker " + worker3695 + " in App app1; granted 2026-11-13; revoked 2026-12-18\n"
		if out := run.Out.String(); out != want {
			t.Fatalf("stdout\n%q\nwant\n%q", out, want)
		}
	})
}

// Item 7: the instructed APP_MEMBERS pre-fold revoke at command level carries
// the claim and the session, like the WORKERS_STAFF one.
func TestGrantRmFoldedInstructedAppMembers4116(t *testing.T) {
	teamGitDir(t)
	srv, calls := snapshotServer1614(t, func(c snapshotCall1614) string {
		switch c.OperationName {
		case "GetBoundSessionEnd":
			return `{"data":{"session":{"id":"s-new","endedAt":null,"endReason":null}}}`
		case "TeamAppIdentity":
			return teamAppIdentityJSON
		case "GetWorkerIdInApp":
			return `{"data":{"worker":{"id":"` + worker3695 + `"}}}`
		case "TeamAppGrants":
			return `{"data":{"appGrants":{"total":0,"items":[]}}}`
		case "TeamPreFoldGrantRmAppMembersInstructed":
			return `{"data":{"revokeAppGrant":{"id":"ag1","name":"APP_MEMBERS","grantedAt":"2026-11-13","revokedAt":"2026-12-18","app":{"id":"app1"},"worker":{"id":"` + worker3695 + `"}}}}`
		}
		t.Errorf("unexpected operation %s", c.OperationName)
		return `{}`
	})
	writeTeamBindingIn(t, os.Getenv(team.GitDirEnv), srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "grant", "rm", "holder-ref", "APP_MEMBERS", "--yes", "--instruction", "task:one", "--app", app1594, "--json", "--server", srv.URL})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var pre *snapshotCall1614
	for i, c := range *calls {
		switch c.OperationName {
		case "TeamPreFoldGrantRmAppMembers", "TeamPreFoldGrantRmWorkersStaff", "TeamPreFoldGrantRmWorkersStaffInstructed":
			t.Fatalf("%s sent for an instructed APP_MEMBERS rm", c.OperationName)
		case "TeamPreFoldGrantRmAppMembersInstructed":
			pre = &(*calls)[i]
		}
	}
	if pre == nil || pre.Session == "" || pre.Variables["instruction"] == nil || pre.Variables["workerRef"] != worker3695 {
		t.Fatalf("the instructed APP_MEMBERS pre-fold revoke must carry the claim and the session: %#v", pre)
	}
	if !strings.Contains(out.String(), `"APP_MEMBERS"`) {
		t.Fatalf("out %s", out.String())
	}
}

// Item 11 (spec check, cor:acl:140:03): rm sends revokeGrant for a PENDING or
// ACTIVE grant and for no other state; every other GrantState is an end state.
// It walks the generated enum, so a state the server adds fails here first.
func TestGrantRmFoldedRevokesOnlyPendingAndActive4116(t *testing.T) {
	for _, st := range gen.AllGrantState {
		t.Run(string(st), func(t *testing.T) {
			r := responses3695()
			r["TeamAppGrants"] = `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g1", "app.members", "AGENT", agent3695, string(st)) + `]}}}`
			r["TeamRevokeGrant"] = `{"data":{"revokeGrant":` + grant3695("g1", "app.members", "AGENT", agent3695, "REVOKED") + `}}`
			calls, _, err := runTeamTask(t, r, "team", "grant", "rm", "role-agent", "APP_MEMBERS", "--holder", "agent", "--yes", "--json")
			live := st == gen.GrantStatePending || st == gen.GrantStateActive
			if sent := len(calls3695(calls, "TeamRevokeGrant")) == 1; sent != live {
				t.Fatalf("state %s: revokeGrant sent = %v, want %v", st, sent, live)
			}
			if live != (err == nil) {
				t.Fatalf("state %s: err %v", st, err)
			}
		})
	}
}

// Item 12: a grant that ended between the read and the revoke comes back in its
// end state. It is not counted, and stderr says which grant and which state, so
// an exit 4 (or a shorter list) is explained.
func TestGrantRmFoldedNotesAGrantThatEndedMeanwhile4116(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":2,"items":[` +
		grant3695("g1", "app.members", "AGENT", agent3695, "ACTIVE") + `,` +
		grant3695("g2", "app.members", "AGENT", agent3695, "ACTIVE") + `]}}}`
	answers := map[string]string{
		"g1": `{"data":{"revokeGrant":` + grant3695("g1", "app.members", "AGENT", agent3695, "REVOKED") + `}}`,
		"g2": `{"data":{"revokeGrant":` + grant3695("g2", "app.members", "AGENT", agent3695, "EXPIRED") + `}}`,
	}
	run := runRevokeByRef4116(t, r, answers, "team", "grant", "rm", "role-agent", "APP_MEMBERS", "--holder", "agent", "--yes", "--json")
	if run.Err != nil {
		t.Fatal(run.Err)
	}
	if out := run.Out.String(); !strings.Contains(out, `"g1"`) || strings.Contains(out, `"g2"`) {
		t.Fatalf("--json %s", out)
	}
	if e := errOut4116(t, run); !strings.Contains(e, "g2") || !strings.Contains(e, "EXPIRED") {
		t.Fatalf("stderr does not name the grant that ended and its state: %q", e)
	}

	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":1,"items":[` + grant3695("g2", "app.members", "AGENT", agent3695, "ACTIVE") + `]}}}`
	run = runRevokeByRef4116(t, r, answers, "team", "grant", "rm", "role-agent", "APP_MEMBERS", "--holder", "agent", "--yes")
	if exitCodeFor(run.Err) != exitcode.NotFound {
		t.Fatalf("err %v, want exit 4", run.Err)
	}
	if e := errOut4116(t, run); !strings.Contains(e, "g2") || !strings.Contains(e, "EXPIRED") {
		t.Fatalf("exit 4 without saying why: stderr %q", e)
	}
}

// Item 14 (spec check, cor:acl:140:05, :03): revokeGrant ends a grant at once,
// so an answer still PENDING or ACTIVE means the revoke did not take. rm fails,
// never exit 0, and names what it had already revoked.
func TestGrantRmFoldedFailsWhenTheRevokeDidNotTake4116(t *testing.T) {
	for _, st := range []string{"ACTIVE", "PENDING"} {
		t.Run(st, func(t *testing.T) {
			r := responses3695()
			r["TeamAppGrants"] = `{"data":{"appGrants":{"total":2,"items":[` +
				grant3695("g1", "app.members", "AGENT", agent3695, "ACTIVE") + `,` +
				grant3695("g2", "app.members", "AGENT", agent3695, "ACTIVE") + `]}}}`
			answers := map[string]string{
				"g1": `{"data":{"revokeGrant":` + grant3695("g1", "app.members", "AGENT", agent3695, "REVOKED") + `}}`,
				"g2": `{"data":{"revokeGrant":` + grant3695("g2", "app.members", "AGENT", agent3695, st) + `}}`,
			}
			run := runRevokeByRef4116(t, r, answers, "team", "grant", "rm", "role-agent", "APP_MEMBERS", "--holder", "agent", "--yes", "--json")
			if run.Err == nil || exitCodeFor(run.Err) == exitcode.NotFound {
				t.Fatalf("a revoke answered %s was accepted: err %v, out %s", st, run.Err, run.Out.String())
			}
			if !strings.Contains(run.Err.Error(), "g2") || !strings.Contains(run.Err.Error(), st) {
				t.Fatalf("the failure does not name the grant and its state: %v", run.Err)
			}
			if e := errOut4116(t, run); !strings.Contains(e, "revoked before the failure: g1") {
				t.Fatalf("stderr does not name the grant already revoked: %q", e)
			}
		})
	}
}

// runRevokeByRef4116 answers each TeamRevokeGrant with the answer staged for
// that grant, in the order the listing gave the grants (rm revokes in that order).
func runRevokeByRef4116(t *testing.T, r map[string]string, answers map[string]string, argv ...string) teamTaskRun {
	t.Helper()
	order := []string{"g1", "g2"}
	var mu sync.Mutex
	n := 0
	writeTeamBinding(t)
	srv, calls := attnServerHook(t, r, func(op string) {
		if op != "TeamRevokeGrant" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for n < len(order) {
			id := order[n]
			n++
			if a, ok := answers[id]; ok && strings.Contains(r["TeamAppGrants"], `"id":"`+id+`"`) {
				setAttnResponse(r, "TeamRevokeGrant", a)
				return
			}
		}
	})
	setTeamBindingServer(t, srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, argv...))
	err := root.Execute()
	return teamTaskRun{Factory: f, Calls: calls, Out: out, Err: err}
}
