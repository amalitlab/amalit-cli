package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmd/team"
	"github.com/hadron-memory/hadron-cli/internal/config"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3749 item 5: `hadron task use <task> --revision <n>` is the claim this
// worktree's later writes send when they name none. It is kept in the session
// binding, so it ends with the worker session.

const (
	useTask3749  = "hrn:node:acme.com:kb:tasks:write-a-node"
	useClaim3749 = `{"revision":7,"task":"` + useTask3749 + `"}`
)

func create3749() []string {
	return []string{"node", "create", "-m", "acme.com::kb", "--loc", "x", "--name", "X"}
}

// bindFor3749 binds the worktree to srv's server, with task as the default when
// it is not blank.
func bindFor3749(t *testing.T, server, task string) {
	t.Helper()
	bindWorktree(t)
	setTeamBindingServer(t, server)
	if task != "" {
		if r := local3749(t, server, "task", "use", task, "--revision", "7"); r.code != 0 {
			t.Fatalf("task use exit %d: %s", r.code, r.errOut)
		}
	}
}

// local3749 runs a command that must make no request.
func local3749(t *testing.T, server string, args ...string) run3749 {
	t.Helper()
	f, out := testFactory(t)
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	root := NewRootCmd(f)
	args = append(append([]string{}, args...), "--server", server)
	root.SetArgs(args)
	r := run3749{}
	if err := root.Execute(); err != nil {
		r.code = renderFailure(f, args, err)
	}
	r.out, r.errOut = out.String(), errOut.String()
	return r
}

func noRequests3749(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("a request was made")
		http.Error(w, "unexpected", 500)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// Every command that takes the flags sends the default when none is given.
func TestTaskUseIsSentByEveryClaimCommand3749(t *testing.T) {
	flows := append(flows3749(t), flow3749{"node authoring-check", []string{"node", "authoring-check", "hrn:node:acme.com:kb:x"}, map[string]int{"NodeAuthoringCheck": 1}, "",
		func(t *testing.T) *httptest.Server {
			return fakeGraphQL(t, map[string]string{"NodeAuthoringCheck": `{"data":{"nodeAuthoringCheck":{"state":"PASS","code":null,"message":null,"role":null,"recovery":null}}}`})
		}})
	for _, fl := range flows {
		t.Run(fl.name, func(t *testing.T) {
			inner := fl.inner(t)
			r := driveUse3749(t, inner, fl.args...)
			if r.code != 0 {
				t.Fatalf("exit %d: %s%s", r.code, r.out, r.errOut)
			}
			for op, n := range fl.ops {
				if got := r.claims[op]; len(got) != n || got[0] != useClaim3749 {
					t.Errorf("%s claims = %v, want %d of %s", op, got, n, useClaim3749)
				}
			}
		})
	}
}

// boundSession3749 answers the end check a bound write makes, which is not the
// fakes' subject, and hands every other request to next.
func boundSession3749(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if bytes.Contains(body, []byte(`"operationName":"GetBoundSessionEnd"`)) {
			_, _ = w.Write([]byte(`{"data":{"session":{"id":"s-new","endedAt":null}}}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// driveUse3749 is drive3749 in a worktree bound to the server it talks to, with
// useTask3749 as its default.
func driveUse3749(t *testing.T, inner *httptest.Server, args ...string) run3749 {
	t.Helper()
	res := run3749{claims: map[string][]string{}}
	srv := httptest.NewServer(recordClaims3749(&res, boundSession3749(inner.Config.Handler)))
	defer srv.Close()
	bindFor3749(t, srv.URL, useTask3749)
	t.Setenv(team.AgentPIDEnv, "")
	r := local3749(t, srv.URL, args...)
	res.out, res.errOut, res.code = r.out, r.errOut, r.code
	return res
}

// A claim on the command replaces the default whole; a half claim is refused,
// never completed from it.
func TestTaskUseFlagsOverride3749(t *testing.T) {
	for _, c := range []struct {
		name, want string
		flags      []string
		code       int
	}{
		{"another task", taskPair3749, named3749, 0},
		{"none", `{"reason":"no task covers \"this\" <yet>","task":"none"}`, none3749, 0},
		{"a reason alone", "", []string{"--authored-reason", reason3749}, exitcode.Usage},
		{"a revision alone", "", []string{"--authored-revision", "9"}, exitcode.Usage},
		{"a task alone", "", []string{"--authored-with", "task1"}, exitcode.Usage},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := driveUse3749(t, nodeInner3749(t, "CreateNode", "createNode"), append(create3749(), c.flags...)...)
			if r.code != c.code {
				t.Fatalf("exit %d, want %d: %s", r.code, c.code, r.errOut)
			}
			if c.code != 0 {
				if r.requests != 0 {
					t.Errorf("%d requests after a refusal", r.requests)
				}
				return
			}
			if got := r.claims["CreateNode"]; len(got) != 1 || got[0] != c.want {
				t.Errorf("claim = %v, want %s", got, c.want)
			}
		})
	}
}

// The default is this session's on this server: a new binding, a removed one, a
// cleared default or another server sends no claim.
func TestTaskUseEnds3749(t *testing.T) {
	run := func(t *testing.T, change func(t *testing.T, path, server string)) []string {
		res := run3749{claims: map[string][]string{}}
		inner := nodeInner3749(t, "CreateNode", "createNode")
		srv := httptest.NewServer(recordClaims3749(&res, boundSession3749(inner.Config.Handler)))
		defer srv.Close()
		bindFor3749(t, srv.URL, useTask3749)
		change(t, filepath.Join(os.Getenv(team.GitDirEnv), team.BindingFileName), srv.URL)
		if r := local3749(t, srv.URL, create3749()...); r.code != 0 {
			t.Fatalf("exit %d: %s", r.code, r.errOut)
		}
		return res.claims["CreateNode"]
	}
	for name, change := range map[string]func(t *testing.T, path, server string){
		"cleared": func(t *testing.T, _, server string) {
			if r := local3749(t, server, "task", "use", "--clear"); r.code != 0 {
				t.Fatal(r.errOut)
			}
		},
		"binding removed": func(t *testing.T, path, _ string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		},
		"another server": func(t *testing.T, _, _ string) { setTeamBindingServer(t, "https://other.example.com") },
	} {
		t.Run(name, func(t *testing.T) {
			if got := run(t, change); len(got) != 1 || got[0] != "" {
				t.Errorf("claims = %v, want one write with none", got)
			}
		})
	}
	t.Run("control: still set", func(t *testing.T) {
		if got := run(t, func(*testing.T, string, string) {}); len(got) != 1 || got[0] != useClaim3749 {
			t.Errorf("claims = %v", got)
		}
	})
}

// The next worker bound here does not inherit it: a bind replaces the binding.
func TestTaskUseIsNotInherited3749(t *testing.T) {
	dir := teamGitDir(t)
	path := filepath.Join(dir, team.BindingFileName)
	staff := `{"data":{"workers":{"total":1,"items":[` + withLiveness(irisWorkerJSON, "false") + `]}}}`
	gql := fakeGraphQL(t, map[string]string{
		"GetUser":            `{"data":{"user":null}}`,
		"Workers":            staff,
		"WorkersRoster":      staff,
		"TeamSessionsPage":   `{"data":{"sessionsPage":{"total":0,"hasMore":false,"items":[]}}}`,
		"TeamMemoryApp":      `{"data":{"memory":{"id":"m1","appId":"capp100000000000000000000"}}}`,
		"GetBoundSessionEnd": `{"data":{"session":{"id":"s-old","endedAt":"2026-08-01T00:00:00Z","endReason":"ended"}}}`,
		"EndTeamSession":     `{"data":{"endSession":{"id":"s-old","endedAt":"2026-08-01T00:00:00Z"}}}`,
		"StartTeamSession":   `{"data":{"startSession":` + startedSessionJSON + `}}`,
	})
	if err := os.WriteFile(path, []byte(`{"sessionId":"s-old","workerId":"wkr-old","appId":"a","server":"`+gql.URL+`","prNumbers":[],"taskUse":{"task":"t","revision":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := local3749(t, gql.URL, "team", "session", "start", "--as", "Iris", "--tool", "claude-code", "-m", "acme.com::eng-team", "--force"); r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "taskUse") || strings.Contains(string(data), "s-old") {
		t.Errorf("the new binding keeps the old default (%v): %s", err, data)
	}
}

func TestTaskUseRefusals3749(t *testing.T) {
	url := noRequests3749(t)
	for _, c := range []struct {
		name, want string
		args       []string
	}{
		{"no revision", "--revision", []string{useTask3749}},
		{"a revision alone", "--revision", []string{"--revision", "7"}},
		{"none", "--authored-with none", []string{"none", "--revision", "7"}},
		{"None", "--authored-with none", []string{" None ", "--revision", "7"}},
		{"blank", "task", []string{" ", "--revision", "7"}},
		{"a bare loc", "node URN", []string{"tasks:write-a-node", "--revision", "7"}},
		{"a negative revision", "--revision", []string{useTask3749, "--revision", "-1"}},
		{"revision 0", "--revision", []string{useTask3749, "--revision", "0"}},
		{"too large a revision", "--revision", []string{useTask3749, "--revision", "2147483648"}},
		{"clear with a task", "--clear", []string{useTask3749, "--clear"}},
		{"clear with a revision", "--clear", []string{"--clear", "--revision", "7"}},
		{"two tasks", "", []string{useTask3749, useTask3749, "--revision", "7"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			bindFor3749(t, url, "")
			path := filepath.Join(os.Getenv(team.GitDirEnv), team.BindingFileName)
			before, _ := os.ReadFile(path)
			r := local3749(t, url, append([]string{"task", "use"}, c.args...)...)
			if r.code != exitcode.Usage || !strings.Contains(r.errOut, c.want) || strings.Contains(r.errOut, "unknown") {
				t.Errorf("exit %d: %s", r.code, r.errOut)
			}
			if after, _ := os.ReadFile(path); string(after) != string(before) {
				t.Errorf("a refused call changed the binding: %s", after)
			}
		})
	}
	set := []string{"task", "use", useTask3749, "--revision", "7"}
	t.Run("no binding", func(t *testing.T) {
		teamGitDir(t)
		if r := local3749(t, url, set...); r.code != exitcode.Usage || !strings.Contains(r.errOut, "worker session") || strings.Contains(r.errOut, "unknown") {
			t.Errorf("exit %d: %s", r.code, r.errOut)
		}
	})
	t.Run("an incomplete binding", func(t *testing.T) {
		path := filepath.Join(teamGitDir(t), team.BindingFileName)
		for _, missing := range []string{"sessionId", "workerId", "appId"} {
			b := map[string]any{"sessionId": "s", "workerId": "w", "appId": "a", "server": url}
			delete(b, missing)
			data, _ := json.Marshal(b)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if r := local3749(t, url, set...); r.code != exitcode.Usage || !strings.Contains(r.errOut, "incomplete") {
				t.Errorf("without %s: exit %d: %s", missing, r.code, r.errOut)
			}
		}
	})
	t.Run("another server's binding", func(t *testing.T) {
		bindFor3749(t, "https://other.example.com", "")
		if r := local3749(t, url, set...); r.code != exitcode.Usage || !strings.Contains(r.errOut, "another server") {
			t.Errorf("exit %d: %s", r.code, r.errOut)
		}
	})
}

// Set, show and clear share one JSON shape, make no request, and whoami shows
// the default to a context that did not set it.
func TestTaskUseReceipts3749(t *testing.T) {
	asking := false // whoami reads the worker's reporting line; task use asks nothing
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !asking {
			t.Error("a request was made")
		}
		http.Error(w, "unexpected", 500)
	}))
	defer srv.Close()
	url := srv.URL
	whoami := func() run3749 {
		asking = true
		defer func() { asking = false }()
		return local3749(t, url, "team", "session", "whoami")
	}
	bindFor3749(t, url, "")
	shape := func(args ...string) string {
		t.Helper()
		r := local3749(t, url, append([]string{"task", "use", "--json"}, args...)...)
		var doc any
		if err := json.Unmarshal([]byte(r.out), &doc); err != nil || r.code != 0 {
			t.Fatalf("%v: exit %d: %s%s", args, r.code, r.out, r.errOut)
		}
		b, _ := json.Marshal(doc)
		return string(b)
	}
	none := `{"cleared":false,"revision":null,"sessionId":"s-new","task":null}`
	set := `{"cleared":false,"revision":7,"sessionId":"s-new","task":"` + useTask3749 + `"}`
	for i, step := range []struct {
		args []string
		want string
	}{
		{nil, none},
		{[]string{useTask3749, "--revision", "7"}, set},
		{nil, set},
		{[]string{"--clear"}, strings.Replace(none, `"cleared":false`, `"cleared":true`, 1)},
		{[]string{"--clear"}, none},
		{nil, none},
	} {
		if got := shape(step.args...); got != step.want {
			t.Errorf("step %d %v = %s, want %s", i, step.args, got, step.want)
		}
	}
	if r := whoami(); strings.Contains(r.out, "task used") {
		t.Errorf("whoami with none: %s", r.out)
	}
	shape(useTask3749, "--revision", "7")
	if r := local3749(t, url, "task", "use"); !strings.Contains(r.out, useTask3749) || !strings.Contains(r.out, "revision 7") {
		t.Errorf("show: %s", r.out)
	}
	if r := whoami(); !strings.Contains(r.out, "task used: "+useTask3749+", revision 7") {
		t.Errorf("whoami: %s%s", r.out, r.errOut)
	}
	teamGitDir(t) // unbound: nothing is set, and that is no error
	for _, args := range [][]string{nil, {"--clear"}} {
		if got := shape(args...); got != strings.Replace(none, `"s-new"`, "null", 1) {
			t.Errorf("unbound %v = %s", args, got)
		}
	}
}

// A refusal of a claim the caller did not type says where it came from.
func TestTaskUseRefusalNamesItsSource3749(t *testing.T) {
	for _, code := range []string{"TASK_USED_NOT_IN_LIST", "AUTHORING_ATTESTATION_STALE"} {
		for _, flags := range [][]string{nil, named3749} {
			t.Run(fmt.Sprintf("%s/%d", code, len(flags)), func(t *testing.T) {
				inner := fakeGraphQL(t, map[string]string{"CreateNode": `{"errors":[{"message":"m","extensions":{"code":"` + code + `","taskAccess":"READABLE","task":"t","taskId":"t1","taskRevision":4}}]}`})
				r := driveUse3749(t, inner, append(create3749(), flags...)...)
				if r.code == 0 || strings.Contains(r.errOut, "hadron task use") != (flags == nil) {
					t.Errorf("exit %d: %s", r.code, r.errOut)
				}
			})
		}
	}
}

// A checkpoint refused for a claim nobody typed says where it came from too.
func TestTaskUseShedReason3749(t *testing.T) {
	for _, command := range []string{"shed", "reset-context"} {
		for _, flags := range [][]string{nil, named3749} {
			t.Run(fmt.Sprintf("%s/%d", command, len(flags)), func(t *testing.T) {
				bindWorktree(t)
				_, rig := shedServer(t, map[string]string{"CreateNode": `{"errors":[{"message":"m","extensions":{"code":"TASK_USED_NOT_IN_LIST"}}]}`})
				r := driveUse3749(t, rig.server, append([]string{"team", "session", command}, flags...)...)
				if r.code != 0 || !strings.Contains(r.errOut, "could not be written (TASK_USED_NOT_IN_LIST") || strings.Contains(r.errOut, "hadron task use") != (flags == nil) {
					t.Errorf("exit %d: %s", r.code, r.errOut)
				}
			})
		}
	}
}

// A write for another App drops the worker session, so it drops the session's
// default too: the claim and the session are sent together or not at all.
func TestTaskUseFollowsTheSessionsApp3749(t *testing.T) {
	const own = "capp100000000000000000000"
	for _, c := range []struct {
		name, app, answer string
		config, sent      bool
	}{
		{"no App", "", "", false, true},
		{"its own id", own, "", false, true},
		{"its own URN", "acme.com:team", own, false, true},
		{"another App", "acme.com:other", "other", false, false},
		{"another App in the config", "acme.com:other", "other", true, false},
		{"an App that cannot be looked up", "acme.com:team", "", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := run3749{claims: map[string][]string{}}
			sessions := map[string]string{}
			inner := nodeInner3749(t, "CreateNode", "createNode").Config.Handler
			srv := httptest.NewServer(recordClaims3749(&res, boundSession3749(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				var req struct {
					OperationName string `json:"operationName"`
				}
				_ = json.Unmarshal(body, &req)
				sessions[req.OperationName] = r.Header.Get("X-Hadron-Session")
				if req.OperationName == "TeamAppIdentity" {
					if c.answer == "" {
						_, _ = w.Write([]byte(`{"errors":[{"message":"m","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`))
						return
					}
					fmt.Fprintf(w, `{"data":{"app":{"id":%q}}}`, c.answer)
					return
				}
				inner.ServeHTTP(w, r)
			}))))
			defer srv.Close()
			bindFor3749(t, srv.URL, useTask3749)
			f, _ := testFactory(t)
			f.IOStreams.ErrOut = io.Discard
			args := append(create3749(), "--server", srv.URL)
			if c.config {
				base := f.ConfigFn
				f.ConfigFn = func() (*config.Config, error) {
					cfg, err := base()
					if err == nil {
						err = cfg.Set("app", c.app)
					}
					return cfg, err
				}
			} else if c.app != "" {
				args = append(args, "--app", c.app)
			}
			root := NewRootCmd(f)
			root.SetArgs(args)
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			wantClaim, wantSession := "", ""
			if c.sent {
				wantClaim, wantSession = useClaim3749, "s-new"
			}
			if got := res.claims["CreateNode"]; len(got) != 1 || got[0] != wantClaim || sessions["CreateNode"] != wantSession {
				t.Errorf("claim %v and session %q, want %q and %q", got, sessions["CreateNode"], wantClaim, wantSession)
			}
		})
	}
}

// A checkpoint always goes out in the bound session, whatever the App, so it
// keeps the default.
func TestTaskUseShedIgnoresTheApp3749(t *testing.T) {
	bindWorktree(t)
	_, rig := shedServer(t, nil)
	r := driveUse3749(t, rig.server, "team", "session", "shed", "--app", "acme.com:other")
	if got := r.claims["CreateNode"]; r.code != 0 || len(got) != 1 || got[0] != useClaim3749 {
		t.Errorf("exit %d, claims %v: %s", r.code, r.claims, r.errOut)
	}
}

// A relaunched agent is sent to recover, not whoami: it must see a default it
// did not set, and that it is sent.
func TestTaskUseIsInRecover3749(t *testing.T) {
	for _, set := range []bool{true, false} {
		for _, asJSON := range []bool{false, true} {
			t.Run(fmt.Sprintf("set %v, json %v", set, asJSON), func(t *testing.T) {
				srv, _ := attnServer(t, recoverResponses2062())
				task := ""
				if set {
					task = useTask3749
				}
				bindFor3749(t, srv.URL, task)
				args := []string{"team", "session", "recover"}
				if asJSON {
					args = append(args, "--json")
				}
				r := local3749(t, srv.URL, args...)
				if r.code != 0 {
					t.Fatalf("exit %d: %s", r.code, r.errOut)
				}
				if !asJSON {
					if strings.Contains(r.out, "task used: "+useTask3749+", revision 7") != set || strings.Contains(r.out, "task used") != set {
						t.Errorf("text: %s", r.out)
					}
					return
				}
				var dto map[string]json.RawMessage
				if err := json.Unmarshal([]byte(r.out), &dto); err != nil {
					t.Fatal(err)
				}
				var got bytes.Buffer
				_ = json.Compact(&got, dto["taskUse"])
				want := "null"
				if set {
					want = `{"task":"` + useTask3749 + `","revision":7}`
				}
				if got.String() != want {
					t.Errorf("taskUse = %s, want %s", got.String(), want)
				}
			})
		}
	}
}

// The preview's refusal is an answer, not an error, and names the source too.
func TestTaskUseAuthoringCheckNamesItsSource3749(t *testing.T) {
	for _, state := range []string{"REFUSED", "PASS"} {
		for _, flags := range [][]string{nil, named3749} {
			t.Run(fmt.Sprintf("%s/%d", state, len(flags)), func(t *testing.T) {
				inner := fakeGraphQL(t, map[string]string{"NodeAuthoringCheck": `{"data":{"nodeAuthoringCheck":{"state":"` + state + `","code":null,"message":null,"role":null,"recovery":null}}}`})
				r := driveUse3749(t, inner, append([]string{"node", "authoring-check", "hrn:node:acme.com:kb:x"}, flags...)...)
				if want := state == "REFUSED" && flags == nil; r.code != 0 || strings.Contains(r.out, "hadron task use") != want {
					t.Errorf("exit %d: %s%s", r.code, r.out, r.errOut)
				}
			})
		}
	}
}
