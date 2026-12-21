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
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#3749 (hadron-server#6623, cor:dmo:060:16): a write says which role task it
// followed. --authored-with takes `none`, --authored-reason is new, the server's
// warning and refusals are shown, and the reason is never printed.

const (
	reason3749   = `no task covers "this" <yet>`
	warning3749  = "A worker session named no task for this write."
	taskPair3749 = `{"revision":4,"task":"task1"}`
)

var (
	none3749  = []string{"--authored-with", "none", "--authored-reason", reason3749}
	named3749 = []string{"--authored-with", "task1", "--authored-revision", "4"}
)

type run3749 struct {
	out, errOut string
	code        int
	requests    int
	claims      map[string][]string // operation -> the canonical JSON of each authoredWith, "" when the key is absent
}

// recordClaims3749 records each request's claim in res, then hands it to next.
func recordClaims3749(res *run3749, next http.Handler) http.Handler {
	var mu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var req struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(body, &req)
		vars := req.Variables
		if in, ok := vars["input"].(map[string]any); ok {
			vars = in
		}
		claim := ""
		if v, ok := vars["authoredWith"]; ok {
			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(v)
			claim = strings.TrimSpace(b.String())
		}
		mu.Lock()
		if r.Method == http.MethodPost {
			res.requests++
		}
		res.claims[req.OperationName] = append(res.claims[req.OperationName], claim)
		mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

// drive3749 runs the real command through a recording proxy in front of inner.
// warnOn names a response key: an answer carrying it also carries the server's
// task-used warning.
func drive3749(t *testing.T, inner *httptest.Server, warnOn string, args ...string) run3749 {
	t.Helper()
	res := run3749{claims: map[string][]string{}}
	srv := httptest.NewServer(recordClaims3749(&res, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		inner.Config.Handler.ServeHTTP(rec, r)
		answer := rec.Body.Bytes()
		if warnOn != "" && bytes.Contains(answer, []byte(`"`+warnOn+`":`)) {
			var doc map[string]any
			if err := json.Unmarshal(answer, &doc); err != nil {
				t.Errorf("stub answer: %v", err)
			}
			doc["extensions"] = map[string]any{"warnings": []any{map[string]any{"path": warnOn, "code": "node.write.task-used-missing", "text": warning3749}}}
			answer, _ = json.Marshal(doc)
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(answer)
	})))
	defer srv.Close()
	f, out := testFactory(t)
	var errOut bytes.Buffer
	f.IOStreams.ErrOut = &errOut
	f.IOStreams.In = strings.NewReader("")
	root := NewRootCmd(f)
	args = append(append([]string{}, args...), "--server", srv.URL)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		res.code = renderFailure(f, args, err)
	}
	res.out, res.errOut = out.String(), errOut.String()
	return res
}

const node3749 = `{"id":"n1","memoryId":"mem1","loc":"x","name":"X","nodeType":"info","tags":[],"updatedAt":"2026-06-14T00:00:00Z"}`

func nodeInner3749(t *testing.T, op, field string) *httptest.Server {
	return fakeGraphQL(t, map[string]string{
		"ResolveUrn": `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`,
		"GetNode":    `{"data":{"node":` + node3749 + `}}`,
		"NodeKind":   `{"data":{"node":{"id":"n1","isRunnable":false}}}`,
		op:           `{"data":{"` + field + `":` + node3749 + `}}`,
	})
}

type flow3749 struct {
	name  string
	args  []string
	ops   map[string]int // the writes that carry the claim, and how often
	field string         // the response key of one of them
	inner func(t *testing.T) *httptest.Server
}

// flows3749 are writes that take the claim, each driven to success.
func flows3749(t *testing.T) []flow3749 {
	tree := t.TempDir()
	for name, text := range map[string]string{"a.md": "A\n", "b.md": "B\n"} {
		if err := os.WriteFile(filepath.Join(tree, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	created := `{"data":{"createNode":` + newRouteNodeJSON + `}}`
	return []flow3749{
		{"node create", []string{"node", "create", "-m", "acme.com::kb", "--loc", "x", "--name", "X"}, map[string]int{"CreateNode": 1}, "createNode",
			func(t *testing.T) *httptest.Server { return nodeInner3749(t, "CreateNode", "createNode") }},
		{"node update --data-merge", []string{"node", "update", "hrn:node:acme.com:kb:x", "--data-merge", `{"x":1}`}, map[string]int{"UpdateNodeDataAuthored": 1}, "updateNodeData",
			func(t *testing.T) *httptest.Server {
				return nodeInner3749(t, "UpdateNodeDataAuthored", "updateNodeData")
			}},
		{"node set-properties", []string{"node", "set-properties", "hrn:node:acme.com:kb:x", "--patch", `{"x":1}`}, map[string]int{"UpdateNodePropertiesAuthored": 1}, "updateNodeProperties",
			func(t *testing.T) *httptest.Server {
				return nodeInner3749(t, "UpdateNodePropertiesAuthored", "updateNodeProperties")
			}},
		// cli#4129: one claim for the whole batch, a dry run's included.
		{"node update-batch", []string{"node", "update-batch", "hrn:node:acme.com:kb:x", "--type", "info", "--reason", "r"}, map[string]int{"UpdateNodes": 1}, "updateNodes",
			func(t *testing.T) *httptest.Server {
				return fakeGraphQL(t, map[string]string{"UpdateNodes": results4068(false, row4068("hrn:node:acme.com:kb:x", "UPDATED", `"reason":null,"revision":2`))})
			}},
		{"node import -r", []string{"node", "import", "-r", tree, "-m", "acme.com::kb"}, map[string]int{"CreateNode": 3}, "createNode",
			func(t *testing.T) *httptest.Server { srv, _ := recordingCreateServer(t); return srv }},
		{"spec supersede", []string{"spec", "supersede", "msg:010:02", "-m", specMem, "--title", "W2 v2", "--yes"}, map[string]int{"CreateSpecNode": 1, "RetireSpec": 1}, "retireSpec", supersedeInner3749},
		{"spec rescind", append([]string{"spec", "rescind", "msg:010:02", "-m", specMem}, rescindArgs...), map[string]int{"RetireSpec": 1}, "retireSpec",
			func(t *testing.T) *httptest.Server {
				return (&rescindServer{t: t, tags: `["spec"]`, abstr: "null"}).serve()
			}},
		{"coding preflight create", preflightCreateArgs("http://unused")[:10], map[string]int{"CreateNode": 1, "UpdateNode": 1}, "createNode",
			func(t *testing.T) *httptest.Server {
				srv, _ := queueGraphQL(t, map[string][]string{
					"GetNodeRaw": {codingRouterWithBody(flatRouterBody), codingRouterWithBody(flatRouterBody)},
					"GetNode":    {newRouteNodeRead(backEdgeJSON)},
					"CreateNode": {created},
					"CreateEdge": {`{"data":{"createEdge":` + newRouteEdgeJSON + `}}`},
					"UpdateNode": {`{"data":{"updateNode":` + newRouteNodeJSON + `}}`},
				})
				return srv
			}},
		{"coding review create", []string{"coding", "review", "create", "thin-resolver", "-m", codingMem, "--trigger", "a resolver changes", "--description", "Resolver fields stay thin."},
			map[string]int{"CreateReviewNode": 1}, "createReviewNode",
			func(t *testing.T) *httptest.Server {
				edge := `{"id":"e_new","name":"Applies when a resolver changes","loc":"l","isRunnable":false,"priority":0,"target":{"id":"root","loc":"review","memoryId":"` + codingMem + `"}}`
				srv, _ := queueGraphQL(t, map[string][]string{
					"GetNode":          {codingRootJSON("review", "", ""), codingNodeJSON("n_new", "review:thin-resolver", "", edge)},
					"CreateReviewNode": {`{"data":{"createReviewNode":{"id":"n_new","memoryId":"mem1","loc":"review:thin-resolver","name":"thin-resolver","nodeType":"info","tags":["review"],"updatedAt":"2026-08-04T00:00:00Z"}}}`},
				})
				return srv
			}},
		{"agent tasks create", append([]string{"agent", "tasks", "create"}, roleTaskArgs2990(t)...), map[string]int{"CreateRoleTask": 1}, "createTaskNode",
			func(t *testing.T) *httptest.Server { return fakeGraphQL(t, roleTaskResponses2990()) }},
		{"team session shed", []string{"team", "session", "shed"}, map[string]int{"CreateNode": 1}, "createNode",
			func(t *testing.T) *httptest.Server {
				bindWorktree(t)
				_, rig := shedServer(t, nil)
				return rig.server
			}},
		{"team session reset-context", []string{"team", "session", "reset-context"}, map[string]int{"CreateNode": 1}, "createNode",
			func(t *testing.T) *httptest.Server {
				bindWorktree(t)
				t.Setenv(team.AgentPIDEnv, "") // not host-run: nothing is signalled
				_, rig := shedServer(t, nil)
				return rig.server
			}},
	}
}

func supersedeInner3749(t *testing.T) *httptest.Server {
	inner, _ := captureSupersedeGraphQL(t, "msg:010:03", map[string]string{
		"ResolveUrn":     resolveSpecJSON,
		"GetNode":        `{"data":{"node":` + cleanSpecDetail + `}}`,
		"GetSpecNodeRaw": `{"data":{"node":` + cleanSpecDetail + `}}`,
		"NodeBatch":      specLintRawBodyStub(cleanSpecDetail),
		"FindNodes":      `{"data":{"nodes":[` + specNodeList("msg", `["spec","p1"]`) + `,` + specNodeList("msg:010", `["spec","p1"]`) + `,` + specNodeList("msg:010:00", `["spec","p1"]`) + `,` + specNodeList("msg:010:02", `["spec","p1"]`) + `]}}`,
		"CreateSpecNode": `{"data":{"createSpecNode":{"id":"new1","memoryId":"mem1","loc":"msg:010:03","name":"msg:010:03 — W2 v2","nodeType":"info","tags":["spec","p1"],"updatedAt":"2026-06-14T00:00:00Z"}}}`,
	})
	return inner
}

// Every claim-taking write of a command carries the claim, in each of its forms,
// and the reason is in no output.
func TestClaimForms3749(t *testing.T) {
	quoted, _ := json.Marshal(reason3749)
	reasonJSON := strings.NewReplacer(`\u003c`, "<", `\u003e`, ">").Replace(string(quoted))
	for _, form := range []struct {
		name, want string
		flags      []string
	}{
		{"none with a reason", `{"reason":` + reasonJSON + `,"task":"none"}`, none3749},
		{"a named task", taskPair3749, named3749},
		{"a named task with a reason", `{"reason":` + reasonJSON + `,"revision":4,"task":"task1"}`, append(append([]string{}, named3749...), "--authored-reason", reason3749)},
	} {
		for _, fl := range flows3749(t) {
			t.Run(form.name+"/"+fl.name, func(t *testing.T) {
				r := drive3749(t, fl.inner(t), "", append(append([]string{}, fl.args...), form.flags...)...)
				if r.code != 0 {
					t.Fatalf("exit %d: %s%s", r.code, r.out, r.errOut)
				}
				for op, n := range fl.ops {
					if len(r.claims[op]) != n {
						t.Errorf("%s sent %d times, want %d (%v)", op, len(r.claims[op]), n, r.claims)
					}
					for _, got := range r.claims[op] {
						if got != form.want {
							t.Errorf("%s authoredWith = %q, want %s", op, got, form.want)
						}
					}
				}
				if strings.Contains(r.out+r.errOut, "no task covers") {
					t.Errorf("the reason is printed: %s%s", r.out, r.errOut)
				}
			})
		}
	}
}

// With no flag these commands send no claim key at all.
func TestNoClaimNoKey3749(t *testing.T) {
	for _, fl := range flows3749(t) {
		if strings.Contains(strings.Join(mapKeys3749(fl.ops), ","), "Authored") {
			continue // the flagless document is another operation, pinned in cli#1685
		}
		t.Run(fl.name, func(t *testing.T) {
			r := drive3749(t, fl.inner(t), "", fl.args...)
			if r.code != 0 {
				t.Fatalf("exit %d: %s", r.code, r.errOut)
			}
			for op := range fl.ops {
				for _, got := range r.claims[op] {
					if got != "" {
						t.Errorf("%s sent authoredWith %s", op, got)
					}
				}
			}
		})
	}
}

func mapKeys3749(m map[string]int) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// A pair the CLI can judge alone is refused before any request; `none` without a
// reason is the server's to refuse, so it is sent.
func TestClaimRefusedBeforeAnyRequest3749(t *testing.T) {
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "unexpected", 500) }))
	defer inner.Close()
	commands := map[string][]string{
		"node create":          {"node", "create", "-m", "acme.com::kb", "--loc", "x", "--name", "X"},
		"node authoring-check": {"node", "authoring-check", "hrn:node:acme.com:kb:x"},
		"preflight create":     preflightCreateArgs("http://unused")[:10],
		"review create":        {"coding", "review", "create", "x", "-m", codingMem, "--trigger", "a thing changes", "--description", "d"},
		"agent tasks create":   append([]string{"agent", "tasks", "create"}, roleTaskArgs2990(t)...),
		"shed":                 {"team", "session", "shed"},
		"reset-context":        {"team", "session", "reset-context"},
	}
	for name, args := range commands {
		for _, c := range []struct {
			name, want string
			flags      []string
		}{
			{"a reason alone", "--authored-reason needs --authored-with", []string{"--authored-reason", reason3749}},
			{"a reason and a revision", "--authored-with", []string{"--authored-reason", reason3749, "--authored-revision", "4"}},
			{"none with a revision", "none", append([]string{"--authored-revision", "4"}, none3749...)},
			{"a blank reason", "--authored-reason", []string{"--authored-with", "none", "--authored-reason", "  "}},
			{"a task and a reason, no revision", "--authored-revision", []string{"--authored-with", "task1", "--authored-reason", reason3749}},
		} {
			t.Run(name+"/"+c.name, func(t *testing.T) {
				if name == "shed" || name == "reset-context" {
					bindWorktree(t)
				}
				r := drive3749(t, inner, "", append(append([]string{}, args...), c.flags...)...)
				if r.code != exitcode.Usage || r.requests != 0 {
					t.Fatalf("exit %d after %d requests, want 2 after none: %s", r.code, r.requests, r.errOut)
				}
				if !strings.Contains(r.errOut, c.want) || strings.Contains(r.errOut, "unknown flag") || strings.Contains(r.errOut, "no task covers") {
					t.Errorf("refusal text: %s", r.errOut)
				}
			})
		}
	}
}

// The refusals exit with a code of their own, keep the server's code in --json,
// and point at the flags only where the command has them.
func TestClaimRefusals3749(t *testing.T) {
	for _, c := range []struct {
		code, pointer string
		exit          int
	}{
		{"TASK_USED_REQUIRED", "--authored-with none --authored-reason", 17},
		{"TASK_USED_NOT_IN_LIST", "amalit agent tasks list", 18},
		{"TASK_USED_NONE_NEEDS_REASON", "--authored-reason", 19},
		{"AUTHORING_ATTESTATION_MISSING", "", 20},
	} {
		body := `{"errors":[{"message":"FIXED SERVER TEXT","extensions":{"code":"` + c.code + `","taskAccess":"READABLE","task":"t","taskId":"t1","taskRevision":4}}]}`
		for _, cmd := range []struct {
			name, op string
			args     []string
			flags    bool
		}{
			{"node create", "CreateNode", []string{"node", "create", "-m", "acme.com::kb", "--loc", "x", "--name", "X", "--authored-with", "none"}, true},
			{"asset link", "CreateAssetReferenceNode", []string{"asset", "link", "a1", "--node", "hrn:node:acme.com:kb:x"}, false},
		} {
			t.Run(c.code+"/"+cmd.name, func(t *testing.T) {
				inner := fakeGraphQL(t, map[string]string{cmd.op: body})
				r := drive3749(t, inner, "", cmd.args...)
				if r.code != c.exit || !strings.Contains(r.errOut, "FIXED SERVER TEXT") {
					t.Fatalf("exit %d, want %d with the server's text: %s", r.code, c.exit, r.errOut)
				}
				if c.pointer != "" {
					if !strings.Contains(r.errOut, c.code) {
						t.Errorf("the refusal names its code: %s", r.errOut)
					}
					if strings.Contains(r.errOut, c.pointer) != cmd.flags {
						t.Errorf("pointer %q shown = %t, want %t: %s", c.pointer, !cmd.flags, cmd.flags, r.errOut)
					}
				}
				if cmd.flags && r.claims["CreateNode"][0] != `{"task":"none"}` {
					t.Errorf("none without a reason is sent as it is: %v", r.claims)
				}
				j := drive3749(t, inner, "", append(append([]string{}, cmd.args...), "--json")...)
				var env struct {
					Error struct {
						Code       int    `json:"code"`
						ServerCode string `json:"serverCode"`
					} `json:"error"`
				}
				if err := json.Unmarshal([]byte(j.out), &env); err != nil || env.Error.Code != c.exit || env.Error.ServerCode != c.code {
					t.Errorf("envelope %+v (%v): %s", env, err, j.out)
				}
			})
		}
	}
}

// The server's warning reaches stderr, once, from every claim-taking door. Red
// on main for updateNodeProperties and retireSpec.
func TestTaskUsedWarningIsShown3749(t *testing.T) {
	flows := flows3749(t)
	for i := range flows {
		switch flows[i].name {
		case "node update --data-merge":
			flows[i].inner = func(t *testing.T) *httptest.Server { return nodeInner3749(t, "UpdateNodeData", "updateNodeData") }
		case "node set-properties":
			flows[i].inner = func(t *testing.T) *httptest.Server {
				return nodeInner3749(t, "UpdateNodeProperties", "updateNodeProperties")
			}
		case "node import -r":
			continue // one line per node written, pinned by the others' door
		}
		fl := flows[i]
		t.Run(fl.name, func(t *testing.T) {
			r := drive3749(t, fl.inner(t), fl.field, fl.args...)
			if r.code != 0 {
				t.Fatalf("exit %d: %s", r.code, r.errOut)
			}
			if n := strings.Count(r.errOut, "warning: [node.write.task-used-missing] "+warning3749); n != 1 {
				t.Errorf("warning shown %d times: %q", n, r.errOut)
			}
			if strings.Contains(r.out, "task-used-missing") {
				t.Errorf("the warning is on stdout: %s", r.out)
			}
		})
	}
}

// A server older than hadron-server#6623 refuses the field and repeats the whole
// claim in its message. The reason stays out of every output, and the rest of
// the message is kept.
func TestReasonNeverEchoed3749(t *testing.T) {
	quoted := `"no task covers \"this\" <yet>"` // as graphql-js inspects the value
	message := `Variable "$input" got invalid value { task: "none", reason: ` + quoted + ` } at "input.authoredWith"; Field "reason" is not defined by type "AuthoredWithInput".`
	text, _ := json.Marshal(message)
	for _, status := range []int{200, 400} {
		for _, jsonOut := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/%t", status, jsonOut), func(t *testing.T) {
				inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(status)
					fmt.Fprintf(w, `{"errors":[{"message":%s,"extensions":{"code":"BAD_USER_INPUT"}}]}`, text)
				}))
				defer inner.Close()
				for _, args := range [][]string{
					{"node", "create", "-m", "acme.com::kb", "--loc", "x", "--name", "X"},
					{"node", "authoring-check", "hrn:node:acme.com:kb:x"},
				} {
					args = append(args, none3749...)
					if jsonOut {
						args = append(args, "--json")
					}
					r := drive3749(t, inner, "", args...)
					all := r.out + r.errOut
					if r.code == 0 || strings.Contains(all, "no task covers") || !strings.Contains(all, "is not defined by type") {
						t.Fatalf("%v exit %d: %s", args[:2], r.code, all)
					}
				}
			})
		}
	}
}

// node authoring-check previews the same claim.
func TestAuthoringCheckNone3749(t *testing.T) {
	inner := fakeGraphQL(t, map[string]string{"NodeAuthoringCheck": `{"data":{"nodeAuthoringCheck":{"state":"REFUSED","code":"AUTHORING_ATTESTATION_MISSING","message":"m","role":"spec","recovery":null}}}`})
	r := drive3749(t, inner, "", append([]string{"node", "authoring-check", "hrn:node:acme.com:kb:x"}, none3749...)...)
	if r.code != 0 || !strings.Contains(r.out, "AUTHORING_ATTESTATION_MISSING") || strings.Contains(r.out+r.errOut, "no task covers") {
		t.Fatalf("exit %d: %s%s", r.code, r.out, r.errOut)
	}
	if got := r.claims["NodeAuthoringCheck"]; len(got) != 1 || got[0] != `{"reason":"no task covers \"this\" <yet>","task":"none"}` {
		t.Errorf("claim = %v", got)
	}
}

// A shed never blocks a reset: --auto with a claim it cannot send exits 0 with
// nothing written, and a refused checkpoint names the server's code.
func TestShedClaim3749(t *testing.T) {
	t.Run("auto", func(t *testing.T) {
		bindWorktree(t)
		_, rig := shedServer(t, nil)
		r := drive3749(t, rig.server, "", "team", "session", "shed", "--auto", "--authored-reason", reason3749)
		if r.code != 0 || r.requests != 0 || !strings.Contains(r.errOut, "--authored-with") || strings.Contains(r.errOut, "no task covers") || strings.Count(r.errOut, "\n") != 1 {
			t.Fatalf("exit %d, %d requests: %q", r.code, r.requests, r.errOut)
		}
		if !strings.Contains(r.errOut, "take-checkpoint --discard") {
			t.Errorf("an unsent clear is reported: %q", r.errOut)
		}
	})
	for _, command := range []string{"shed", "reset-context"} {
		for _, code := range []string{"TASK_USED_REQUIRED", "TASK_USED_NOT_IN_LIST", "TASK_USED_NONE_NEEDS_REASON", "AUTHORING_ATTESTATION_MISSING"} {
			t.Run(command+"/"+code, func(t *testing.T) {
				bindWorktree(t)
				t.Setenv(team.AgentPIDEnv, "")
				_, rig := shedServer(t, map[string]string{"CreateNode": `{"errors":[{"message":"SERVER PROSE","extensions":{"code":"` + code + `"}}]}`})
				r := drive3749(t, rig.server, "", "team", "session", command)
				if r.code != 0 || !strings.Contains(r.errOut, "could not be written ("+code+")") || strings.Contains(r.errOut, "SERVER PROSE") {
					t.Fatalf("exit %d: %q", r.code, r.errOut)
				}
				// Nothing is handed to the host, so a refused checkpoint resets no one.
				if _, err := os.Lstat(filepath.Join(os.Getenv(team.GitDirEnv), delivery.RelaunchStampFile)); !os.IsNotExist(err) {
					t.Errorf("a refused checkpoint left a relaunch stamp: %v", err)
				}
			})
		}
	}
}

// The other authoring refusals keep exit 1 and carry the server's code too.
func TestOtherClaimRefusalsKeepTheirCode3749(t *testing.T) {
	for _, code := range []string{"AUTHORING_ATTESTATION_WRONG_TASK", "AUTHORING_ATTESTATION_STALE", "AUTHOR_TASK_BROKEN"} {
		inner := fakeGraphQL(t, map[string]string{"CreateNode": `{"errors":[{"message":"m","extensions":{"code":"` + code + `","taskAccess":"READABLE","task":"t","taskId":"t1","taskRevision":4}}]}`})
		r := drive3749(t, inner, "", append([]string{"node", "create", "-m", "acme.com::kb", "--loc", "x", "--name", "X", "--json"}, named3749...)...)
		if r.code != exitcode.Error || !strings.Contains(r.out, `"serverCode": "`+code+`"`) {
			t.Errorf("%s: exit %d: %s", code, r.code, r.out)
		}
	}
}

// --template creates nothing, so it refuses a claim flag by name, half pair or not.
func TestTemplateRefusesTheClaimFlags3749(t *testing.T) {
	for _, flags := range [][]string{{"--authored-with", "task1"}, named3749, none3749} {
		run := runRoleTask2990(t, map[string]string{}, append([]string{"--template"}, flags...)...)
		if run.err == nil || exitCodeFor(run.err) != exitcode.Usage || !strings.Contains(run.err.Error(), "--template prints the template") || !strings.Contains(run.err.Error(), "--authored-with") {
			t.Errorf("%v: %v", flags, run.err)
		}
	}
}

// The help of every listed command names the three flags and the two facts a
// caller needs before typing a reason or `none`.
func TestClaimHelp3749(t *testing.T) {
	for _, path := range []string{
		"node create", "node update", "node set-properties", "node merge", "node import", "node authoring-check", "replace text",
		"spec new", "spec edit", "spec replace", "spec supersede", "spec rescind", "spec extract",
		"coding preflight create", "coding review create", "agent tasks create", "team session shed", "team session reset-context",
	} {
		t.Run(path, func(t *testing.T) {
			f, out := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append(strings.Fields(path), "--help"))
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			help := strings.Join(strings.Fields(out.String()), " ")
			for _, want := range []string{
				"--authored-with", "--authored-revision", "--authored-reason",
				"shown to every reader of the node", "plain text even in an encrypted memory",
				"`none` counts as no claim", "AUTHORING_ATTESTATION_MISSING", "amalit agent tasks list",
			} {
				if !strings.Contains(help, want) {
					t.Errorf("help lacks %q", want)
				}
			}
		})
	}
	// Outside the list nothing changes.
	for _, path := range []string{"node move", "node delete", "node get", "edge create", "comment create", "team session take-checkpoint"} {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs(append(strings.Fields(path), "--help"))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "--authored-") {
			t.Errorf("%s takes no claim", path)
		}
	}
}
