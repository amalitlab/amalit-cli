package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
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
// the caller does not manage. Rendered as the binary renders it (renderError):
// exit 8 and the same bytes on each stream for both, with no App ref echoed:
// nothing tells the two apart. --json and text mode are pinned separately, and
// stdout and stderr are checked on their own (cli#4125 item 4): --json puts the
// error envelope on stdout and nothing on stderr; text mode puts one line on
// stderr and nothing on stdout.
func TestGrantAddFoldedNotManagerHasNoAppTell4116(t *testing.T) {
	refusal := `{"errors":[{"message":"Only a person who manages the App can do that.","path":["createGrant"],"extensions":{"code":"GRANT_NOT_MANAGER"}}]}`
	type result struct {
		out, errOut string
		exit        int
	}
	run := func(app string, asJSON bool) result {
		r := responses3695()
		r["TeamCreateGrant"] = refusal
		argv := []string{"team", "grant", "add", "holder-ref", "APP_MEMBERS", "--holder", "agent", "--reason", "r", "--app", app}
		if asJSON {
			argv = append(argv, "--json")
		}
		res := runTeamTaskFactory(t, r, argv...)
		if res.Err == nil {
			t.Fatalf("app %s: a GRANT_NOT_MANAGER refusal succeeded", app)
		}
		exit := renderError(res.Factory, res.Err)
		return result{out: res.Out.String(), errOut: errOut4116(t, res), exit: exit}
	}
	for _, asJSON := range []bool{true, false} {
		name := "text"
		if asJSON {
			name = "json"
		}
		t.Run(name, func(t *testing.T) {
			known := run("hrn:app:acme.com:managed-elsewhere", asJSON)
			unknown := run("hrn:app:acme.com:no-such-app", asJSON)
			if known.exit != exitcode.Forbidden {
				t.Fatalf("exit %d, want %d (forbidden)", known.exit, exitcode.Forbidden)
			}
			if known != unknown {
				t.Fatalf("an unknown App and an unmanaged one read differently:\n known   %+v\n unknown %+v", known, unknown)
			}
			if asJSON {
				// --json: the envelope is on stdout, stderr stays empty.
				if known.errOut != "" {
					t.Fatalf("--json refusal wrote to stderr: %q", known.errOut)
				}
				var env struct {
					Error struct {
						Code    int    `json:"code"`
						Message string `json:"message"`
						Server  string `json:"serverCode"`
					} `json:"error"`
				}
				if err := json.Unmarshal([]byte(known.out), &env); err != nil {
					t.Fatalf("stdout is not the JSON error envelope: %v: %q", err, known.out)
				}
				if env.Error.Code != exitcode.Forbidden || env.Error.Server != "GRANT_NOT_MANAGER" || env.Error.Message != "Only a person who manages the App can do that." {
					t.Fatalf("envelope %+v", env.Error)
				}
			} else {
				// text: one line on stderr, stdout empty.
				if known.out != "" {
					t.Fatalf("a text-mode refusal wrote to stdout: %q", known.out)
				}
				if want := "amalit: Only a person who manages the App can do that.\n"; known.errOut != want {
					t.Fatalf("text-mode stderr %q, want %q", known.errOut, want)
				}
			}
			for _, leak := range []string{"managed-elsewhere", "no-such-app", "unknown App", "does not exist"} {
				if strings.Contains(known.out+known.errOut, leak) {
					t.Fatalf("the refusal says %q", leak)
				}
			}
		})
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
		if want := "created a pending workers.staff grant; it allows nothing until a person signs it; next: amalit team grant request-signature g-new\n"; errOut4116(t, run) != want {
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
	if pre == nil || pre.Session == "" || pre.Variables["workerRef"] != worker3695 {
		t.Fatalf("the instructed APP_MEMBERS pre-fold revoke must carry the claim and the session: %#v", pre)
	}
	instruction, ok := pre.Variables["instruction"].(map[string]any)
	if !ok || instruction["kind"] != "TASK" || instruction["ref"] != "one" {
		t.Fatalf("the pre-fold revoke's instruction is %#v, want kind TASK ref one (from --instruction task:one)", pre.Variables["instruction"])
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
			if !live {
				// Nothing was live, so nothing was revoked: exit 4, not a bare error.
				if got := exitCodeFor(err); got != exitcode.NotFound {
					t.Fatalf("state %s: exit %d, want %d", st, got, exitcode.NotFound)
				}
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
			if got := exitCodeFor(run.Err); got != exitcode.Error {
				t.Fatalf("a revoke answered %s exited %d, want %d (exitcode.Error): err %v, out %s", st, got, exitcode.Error, run.Err, run.Out.String())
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

// runRevokeByRef4116 answers each TeamRevokeGrant with the answer staged for the
// grant id the request names (its `ref` variable), never by call order or by what
// the listing fixture happens to contain (cli#4125 item 6). A ref with no staged
// answer fails the test. Every other operation goes to the shared fake server.
func runRevokeByRef4116(t *testing.T, r map[string]string, answers map[string]string, argv ...string) teamTaskRun {
	t.Helper()
	writeTeamBinding(t)
	inner, calls := attnServer(t, r)
	target, err := url.Parse(inner.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		req.Body = io.NopCloser(bytes.NewReader(raw))
		var body struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(raw, &body)
		if body.OperationName == "TeamRevokeGrant" {
			ref, _ := body.Variables["ref"].(string)
			a, ok := answers[ref]
			if !ok {
				t.Errorf("revokeGrant sent for %q, which no answer is staged for", ref)
				a = `{"errors":[{"message":"unexpected grant"}]}`
			}
			*calls = append(*calls, attnCall{Op: "TeamRevokeGrant", Vars: body.Variables})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(a))
			return
		}
		proxy.ServeHTTP(w, req)
	}))
	t.Cleanup(front.Close)
	setTeamBindingServer(t, front.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", front.URL}, argv...))
	err = root.Execute()
	return teamTaskRun{Factory: f, Calls: calls, Out: out, Err: err}
}

// cli#4125 item 1: a revoke that does not take (the answer is still PENDING or
// ACTIVE) does not stop the loop. rm tries every live grant of the holder, and
// then the pre-fold row, and fails at the end naming each grant still live, so
// the user learns the whole state in one run. The exit stays non-zero (exit 1)
// whenever anything is left live.
func TestGrantRmFoldedKeepsGoingPastARevokeThatDidNotTake4125(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":4,"items":[` +
		grant3695("g1", "workers.staff", "WORKER", worker3695, "ACTIVE") + `,` +
		grant3695("g2", "workers.staff", "WORKER", worker3695, "ACTIVE") + `,` +
		grant3695("g3", "workers.staff", "WORKER", worker3695, "PENDING") + `,` +
		grant3695("g4", "workers.staff", "WORKER", worker3695, "ACTIVE") + `]}}}`
	answers := map[string]string{
		"g1": `{"data":{"revokeGrant":` + grant3695("g1", "workers.staff", "WORKER", worker3695, "REVOKED") + `}}`,
		"g2": `{"data":{"revokeGrant":` + grant3695("g2", "workers.staff", "WORKER", worker3695, "ACTIVE") + `}}`,
		"g3": `{"data":{"revokeGrant":` + grant3695("g3", "workers.staff", "WORKER", worker3695, "PENDING") + `}}`,
		"g4": `{"data":{"revokeGrant":` + grant3695("g4", "workers.staff", "WORKER", worker3695, "REVOKED") + `}}`,
	}
	run := runRevokeByRef4116(t, r, answers, "team", "grant", "rm", "holder-ref", "WORKERS_STAFF", "--yes")
	if got := exitCodeFor(run.Err); got != exitcode.Error {
		t.Fatalf("exit %d, want %d: %v", got, exitcode.Error, run.Err)
	}
	for _, want := range []string{"g2", "ACTIVE", "g3", "PENDING"} {
		if !strings.Contains(run.Err.Error(), want) {
			t.Fatalf("the failure does not name %q: %v", want, run.Err)
		}
	}
	for _, not := range []string{"g1", "g4"} {
		if strings.Contains(run.Err.Error(), not) {
			t.Fatalf("the failure names %s, which was revoked: %v", not, run.Err)
		}
	}
	if got := len(calls3695(run.Calls, "TeamRevokeGrant")); got != 4 {
		t.Fatalf("revokeGrant sent %d times, want 4 (one per live grant)", got)
	}
	if got := len(calls3695(run.Calls, "TeamPreFoldGrantRmWorkersStaff")); got != 1 {
		t.Fatalf("the pre-fold row was tried %d times, want 1", got)
	}
	e := errOut4116(t, run)
	// The earlier App grant (the fixture's pre-fold revoke succeeds as ag1) is revoked too, after
	// the signed ones, so the note names it (blind P2 on #4140).
	if !strings.Contains(e, "revoked before the failure: g1, g4, App grant ag1") {
		t.Fatalf("stderr does not name what was revoked, the earlier App grant included: %q", e)
	}
	if !strings.Contains(e, "still live after its revoke: g2 came back ACTIVE, g3 came back PENDING") {
		t.Fatalf("stderr does not name the grants still live: %q", e)
	}
}

// cli#4125 item 1, the other branch: a revoke that fails outright (the server
// refuses or the transport breaks) stops the loop, since the next one would meet
// the same fault, and the failure names every grant it did not try and the
// pre-fold row, so none is left unnamed.
func TestGrantRmFoldedNamesWhatItDidNotTryAfterAnError4125(t *testing.T) {
	r := responses3695()
	r["TeamAppGrants"] = `{"data":{"appGrants":{"total":3,"items":[` +
		grant3695("g1", "workers.staff", "WORKER", worker3695, "ACTIVE") + `,` +
		grant3695("g2", "workers.staff", "WORKER", worker3695, "ACTIVE") + `,` +
		grant3695("g3", "workers.staff", "WORKER", worker3695, "ACTIVE") + `]}}}`
	answers := map[string]string{
		"g1": `{"data":{"revokeGrant":` + grant3695("g1", "workers.staff", "WORKER", worker3695, "REVOKED") + `}}`,
		"g2": `{"errors":[{"message":"Only a person who manages the App can do that.","extensions":{"code":"GRANT_NOT_MANAGER"}}]}`,
	}
	run := runRevokeByRef4116(t, r, answers, "team", "grant", "rm", "holder-ref", "WORKERS_STAFF", "--yes")
	if got := exitCodeFor(run.Err); got != exitcode.Forbidden {
		t.Fatalf("exit %d, want %d: %v", got, exitcode.Forbidden, run.Err)
	}
	if got := len(calls3695(run.Calls, "TeamRevokeGrant")); got != 2 {
		t.Fatalf("revokeGrant sent %d times, want 2 (g1, then g2's refusal stops the loop)", got)
	}
	e := errOut4116(t, run)
	if !strings.Contains(e, "revoked before the failure: g1") {
		t.Fatalf("stderr does not name what was revoked: %q", e)
	}
	if !strings.Contains(e, "not tried: g3, the earlier App grant") {
		t.Fatalf("stderr does not name what was not tried: %q", e)
	}
}

// cli#4125 item 2: the rm help says only what rm does. A grant that ended
// between the read and its revoke is noted when the server returns it in an end
// state it did not give it (withdrawn, holder gone, expired, spent); one revoked
// by someone else comes back REVOKED, which rm lists as revoked with no note, and
// the help must not promise otherwise. The loop's behaviour is stated too.
func TestAppGrantRmHelpStatesWhatRmDoes4125(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "grant", "rm", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"WITHDRAWN", "HOLDER_GONE", "EXPIRED", "SPENT", "REVOKED", "keeps going", "still live", "with no note"} {
		if !strings.Contains(help, want) {
			t.Fatalf("the rm help does not say %q", want)
		}
	}
}
