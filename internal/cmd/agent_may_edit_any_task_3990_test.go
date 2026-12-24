package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#3990 (hadron-server#5902, cor:agt:050:09): agent create and update set
// Agent.mayEditAnyTask and agent get shows it. The server refuses the setting under a worker
// session, so a write that NAMES it carries the worktree's bound session; without it the server
// would judge a worker as the person behind it and the refusal would never happen. A write that
// does not name it is what it was before: the old documents, no session.

const (
	createMay3990 = "CreateAgentWithMayEditAnyTask"
	updateMay3990 = "UpdateAgentWithMayEditAnyTask"
	getMay3990    = "GetAgentMayEditAnyTask"
)

func agentWithMay3990(v string) string {
	return strings.Replace(agentJSON, `"usesTasks":true,`, `"usesTasks":true,"mayEditAnyTask":`+v+`,"lifecycle":"SHORT_LIVED","contextCap":9000,"openTaskLimit":7,"defaultChatHome":"PERSONAL",`, 1)
}

func mayOK3990(v string) map[string]string {
	return map[string]string{
		createMay3990: `{"data":{"createAgent":` + agentWithMay3990(v) + `}}`,
		updateMay3990: `{"data":{"updateAgent":` + agentWithMay3990(v) + `}}`,
	}
}

type mayWrite3990 struct {
	op   string
	args []string
}

func mayWrites3990() map[string]mayWrite3990 {
	return map[string]mayWrite3990{
		"create": {createMay3990, []string{"agent", "create", "--name", "Engineer"}},
		"update": {updateMay3990, []string{"agent", "update", "agt1"}},
	}
}

func with3990(args []string, more ...string) []string {
	return append(append([]string{}, args...), more...)
}

// Acceptance 1: the flag sends true, =false sends false; the receipt says what the server returned.
func TestAgentMayEditAnyTaskOnTheWire3990(t *testing.T) {
	for name, w := range mayWrites3990() {
		for flag, want := range map[string]bool{"--may-edit-any-task": true, "--may-edit-any-task=false": false} {
			t.Run(name+flag, func(t *testing.T) {
				word := map[bool]string{true: "true", false: "false"}[want]
				calls, out, err := runTeamTask(t, mayOK3990(word), with3990(w.args, flag)...)
				if err != nil {
					t.Fatal(err)
				}
				c := mg3624Only(t, *calls, w.op)
				if got, ok := c.Vars["mayEditAnyTask"]; !ok || got != want {
					t.Fatalf("mayEditAnyTask on the wire, want %t: %s", want, c.RawVars)
				}
				// A flag that was not passed is absent, never null: null clears a context cap.
				var vars map[string]json.RawMessage
				if err := json.Unmarshal(c.RawVars, &vars); err != nil {
					t.Fatal(err)
				}
				for k, v := range vars {
					if string(v) == "null" {
						t.Fatalf("%s was sent as null: %s", k, c.RawVars)
					}
				}
				if !strings.Contains(out, "  may edit any task: "+word+"\n") {
					t.Fatalf("the receipt must show the returned setting:\n%s", out)
				}
				// The document selects these too; a receipt shows only what the write named.
				for _, other := range []string{"lifecycle:", "context cap:", "open task limit:", "default chat home:"} {
					if strings.Contains(out, other) {
						t.Fatalf("the receipt shows %q, which this write did not send:\n%s", other, out)
					}
				}
				_, jout, err := runTeamTask(t, mayOK3990(word), with3990(w.args, flag, "--json")...)
				if err != nil || !strings.Contains(jout, `"mayEditAnyTask": `+word) {
					t.Fatalf("--json receipt: %v\n%s", err, jout)
				}
				for _, other := range []string{`"lifecycle"`, `"contextCap"`, `"openTaskLimit"`, `"defaultChatHome"`} {
					if strings.Contains(jout, other) {
						t.Fatalf("--json has %s, which this write did not send:\n%s", other, jout)
					}
				}
			})
		}
	}
}

// The receipt is the server's answer, never the flag.
func TestAgentMayEditAnyTaskReceiptIsTheServersAnswer3990(t *testing.T) {
	for name, w := range mayWrites3990() {
		t.Run(name, func(t *testing.T) {
			_, out, err := runTeamTask(t, mayOK3990("false"), with3990(w.args, "--may-edit-any-task")...)
			if err != nil || !strings.Contains(out, "  may edit any task: false\n") {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}

// Acceptance 1 and 3: without the flag nothing about it is sent, no session is sent, and an
// unusable binding does not stop the write, exactly as before.
func TestAgentWritesWithoutTheMayEditFlagAreUnchanged3990(t *testing.T) {
	for name, w := range mayWrites3990() {
		op := map[string]string{"create": "CreateAgent", "update": "UpdateAgent"}[name]
		field := map[string]string{"create": "createAgent", "update": "updateAgent"}[name]
		for _, bind := range []string{"", "ok", "corrupt", "other", "incomplete"} {
			t.Run(name+"/"+bind, func(t *testing.T) {
				calls, stderr, code, _ := mg3624Run(t, bind, map[string]string{op: `{"data":{"` + field + `":` + agentJSON + `}}`},
					with3990(w.args, "--description", "d")...)
				if code != 0 {
					t.Fatalf("exit %d: %s", code, stderr)
				}
				c := mg3624Only(t, calls, op)
				if len(calls) != 1 || c.Session != "" || strings.Contains(string(c.RawVars)+c.Query, "mayEditAnyTask") {
					t.Fatalf("want one %s with no session and no mayEditAnyTask, got %+v", op, calls)
				}
			})
		}
	}
}

// Acceptance 2: bound sends the session, unbound sends none and still works.
func TestAgentMayEditAnyTaskSendsTheBoundSession3990(t *testing.T) {
	for name, w := range mayWrites3990() {
		for bind, want := range map[string]string{"ok": "s-new", "": ""} {
			for _, flag := range []string{"--may-edit-any-task", "--may-edit-any-task=false"} {
				t.Run(name+"/"+bind+flag, func(t *testing.T) {
					calls, stderr, code, _ := mg3624Run(t, bind, mayOK3990("true"), with3990(w.args, flag)...)
					if code != 0 {
						t.Fatalf("exit %d: %s", code, stderr)
					}
					if got := mg3624Only(t, calls, w.op).Session; got != want {
						t.Fatalf("sent session %q, want %q", got, want)
					}
				})
			}
		}
	}
}

// Acceptance 2 and 4: a worker session's refusal exits 8 with the server's code, and NOTHING else
// is sent: no default chat home before it, no index ref or install after it, no retry as the
// person. The recorder counts every request.
func TestAgentMayEditAnyTaskWorkerRefusalChangesNothing3990(t *testing.T) {
	const refused = `{"errors":[{"message":"a worker session never manages an Agent (mayEditAnyTask); its manager does it as themselves.","extensions":{"code":"AGENT_MANAGEMENT_WORKER_SESSION_REFUSED"}}]}`
	for name, w := range map[string]mayWrite3990{
		"create": {createMay3990, []string{"agent", "create", "--name", "Engineer", "--slug", "eng", "--open-task-limit", "3",
			"--install-into", "hrn:app:acme.com:eng-team"}},
		"update": {updateMay3990, []string{"agent", "update", "agt1", "--name", "Renamed", "--open-task-limit", "3",
			"--default-chat-home", "PERSONAL", "--tasks-index", "hrn:node:acme.com:sys:tasks", "--processes-index", ""}},
		"update, home cleared": {updateMay3990, []string{"agent", "update", "agt1", "--clear-default-chat-home"}},
	} {
		t.Run(name, func(t *testing.T) {
			url, calls := mgHeaderServer1503(t, map[string]string{w.op: refused})
			writeTeamBinding(t)
			setTeamBindingServer(t, url)
			_, err := mgRun(t, url, with3990(w.args, "--may-edit-any-task")...)
			if code := exitCodeFor(err); code != exitcode.Forbidden {
				t.Fatalf("exit %d, want %d: %v", code, exitcode.Forbidden, err)
			}
			if !strings.Contains(err.Error(), "a worker session never manages an Agent (mayEditAnyTask)") {
				t.Fatalf("the server's words must reach the user: %v", err)
			}
			var coded interface{ ServerCode() string }
			if !errors.As(err, &coded) || coded.ServerCode() != "AGENT_MANAGEMENT_WORKER_SESSION_REFUSED" {
				t.Fatalf("the refusal code must survive for the --json envelope: %v", err)
			}
			got := calls()
			if len(got) != 2 || got[0].op != "GetBoundSessionEnd" || got[1].op != w.op || got[1].session != "s-new" {
				t.Fatalf("request sequence = %+v, want the session-end read then one %s carrying s-new", got, w.op)
			}
		})
	}
}

// Acceptance 2: a binding that cannot be trusted stops the command before any request; a session
// the server no longer accepts exits 5 after one request and is never retried as the person.
func TestAgentMayEditAnyTaskFailsClosedOnAnUnusableBinding3990(t *testing.T) {
	for name, w := range mayWrites3990() {
		args := with3990(w.args, "--may-edit-any-task")
		if name == "update" {
			args = append(args, "--default-chat-home", "PERSONAL")
		}
		for _, bind := range []string{"corrupt", "other", "incomplete"} {
			t.Run(name+"/"+bind, func(t *testing.T) {
				calls, stderr, code, _ := mg3624Run(t, bind, mayOK3990("true"), args...)
				if code != exitcode.Usage || len(calls) != 0 {
					t.Fatalf("exit %d with %d request(s), want %d and none: %v", code, len(calls), exitcode.Usage, calls)
				}
				if !strings.Contains(stderr, "nothing was sent") {
					t.Fatalf("the refusal must say nothing was sent: %s", stderr)
				}
			})
		}
		t.Run(name+"/not-live", func(t *testing.T) {
			calls, _, code, _ := mg3624Run(t, "ok", map[string]string{w.op: mg3624Err("SESSION_NOT_LIVE")}, args...)
			if code != exitcode.Conflict || len(calls) != 1 {
				t.Fatalf("exit %d with %v, want %d after one request", code, calls, exitcode.Conflict)
			}
		})
	}
}

// Acceptance 4: every other field of the write goes in the same request.
func TestAgentMayEditAnyTaskCombinesInOneWrite3990(t *testing.T) {
	for name, tc := range map[string]struct {
		op   string
		args []string
		want map[string]any
		text []string
	}{
		"create": {createMay3990, []string{"agent", "create", "--name", "Engineer", "--slug", "eng", "--org", "hrn:org:acme.com",
			"--description", "d", "--type", "CHATBOT", "--visibility", "ORGANIZATION", "--system-memory", "mem1", "--surface", "web",
			"--persona-role", "eng", "--member-roles", "owner,member", "--uses-tasks=false", "--reset-context-after-task=false",
			"--lifecycle", "SHORT_LIVED", "--context-cap", "9000", "--open-task-limit", "7"},
			map[string]any{"name": "Engineer", "slug": "eng", "orgRef": "hrn:org:acme.com", "description": "d", "agentType": "CHATBOT",
				"visibility": "ORGANIZATION", "systemMemoryRef": "mem1", "surfaces": []any{"web"}, "personaRole": "eng",
				"memberRoles": []any{"owner", "member"}, "usesTasks": false, "resetContextAfterTask": false,
				"lifecycle": "SHORT_LIVED", "contextCap": float64(9000), "openTaskLimit": float64(7), "mayEditAnyTask": true},
			[]string{"  lifecycle: SHORT_LIVED\n", "  context cap: 9000 tokens\n", "  open task limit: 7\n", "  may edit any task: true\n"}},
		"update": {updateMay3990, []string{"agent", "update", "agt1", "--name", "N", "--description", "d", "--type", "CHATBOT",
			"--visibility", "ORGANIZATION", "--system-memory", "mem1", "--surface", "web", "--urn", "renamed", "--persona-role", "eng",
			"--member-roles", "owner,member", "--uses-tasks=false", "--reset-context-after-task=false", "--listed-on-marketplace=false",
			"--register-mention-only", "--lifecycle", "SHORT_LIVED", "--context-cap", "9000", "--open-task-limit", "7",
			"--default-chat-home", "PERSONAL"},
			map[string]any{"ref": "agt1", "name": "N", "description": "d", "agentType": "CHATBOT",
				"visibility": "ORGANIZATION", "systemMemoryRef": "mem1", "surfaces": []any{"web"}, "urn": "renamed", "personaRole": "eng",
				"memberRoles": []any{"owner", "member"}, "usesTasks": false, "resetContextAfterTask": false, "listedOnMarketplace": false,
				"registerDefaults": map[string]any{"mentionOnly": true},
				"lifecycle":        "SHORT_LIVED", "contextCap": float64(9000), "openTaskLimit": float64(7), "defaultChatHome": "PERSONAL", "mayEditAnyTask": true},
			[]string{"  lifecycle: SHORT_LIVED\n", "  context cap: 9000 tokens\n", "  open task limit: 7\n", "  default chat home: PERSONAL\n", "  may edit any task: true\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			calls, out, err := runTeamTask(t, mayOK3990("true"), with3990(tc.args, "--may-edit-any-task")...)
			if err != nil {
				t.Fatal(err)
			}
			if len(*calls) != 1 {
				t.Fatalf("want one request, got %v", *calls)
			}
			got, _ := json.Marshal(mg3624Only(t, *calls, tc.op).Vars)
			want, _ := json.Marshal(tc.want)
			if string(got) != string(want) {
				t.Fatalf("variables\n got %s\nwant %s", got, want)
			}
			for _, line := range tc.text {
				if !strings.Contains(out, line) {
					t.Fatalf("receipt lacks %q:\n%s", line, out)
				}
			}
		})
	}
}

// The clears stay clears in the combined write: an explicit null, with the setting beside it.
func TestAgentMayEditAnyTaskKeepsTheClears3990(t *testing.T) {
	calls, _, err := runTeamTask(t, mayOK3990("true"), "agent", "update", "agt1", "--may-edit-any-task",
		"--clear-default-chat-home", "--no-context-cap", "--clear-register-defaults")
	if err != nil {
		t.Fatal(err)
	}
	c := mg3624Only(t, *calls, updateMay3990)
	var vars map[string]json.RawMessage
	if err := json.Unmarshal(c.RawVars, &vars); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"defaultChatHome", "contextCap", "registerDefaults"} {
		if v, ok := vars[k]; !ok || string(v) != "null" {
			t.Fatalf("%s must be an explicit null: %s", k, c.RawVars)
		}
	}
	if len(*calls) != 1 {
		t.Fatalf("want one request, got %v", *calls)
	}
}

// Index refs and the install are their own mutations: they follow an accepted write.
func TestAgentMayEditAnyTaskFollowUpRequestsStillRun3990(t *testing.T) {
	r := mayOK3990("true")
	r["SetAgentIndexRefs"] = `{"data":{"setAgentIndexRefs":` + agentJSON + `}}`
	calls, stderr, code, _ := mg3624Run(t, "", r, "agent", "update", "agt1", "--may-edit-any-task", "--tasks-index", "hrn:node:acme.com:sys:tasks")
	if code != 0 || len(calls) != 2 || calls[0].Op != updateMay3990 || calls[1].Op != "SetAgentIndexRefs" {
		t.Fatalf("exit %d, %v: %s", code, calls, stderr)
	}
}

// When the combined write was refused, nothing was written, so the partial-failure note must stay
// silent; when a later request fails, the first write happened and the note says so.
func TestAgentMayEditAnyTaskHomeNote3990(t *testing.T) {
	const note = "earlier changes in this command were already written"
	args := []string{"agent", "update", "agt1", "--may-edit-any-task", "--default-chat-home", "PERSONAL", "--tasks-index", "hrn:node:acme.com:sys:tasks"}
	_, stderr, code, _ := mg3624Run(t, "", map[string]string{updateMay3990: mg3624Err("FORBIDDEN")}, args...)
	if code == 0 || strings.Contains(stderr, note) {
		t.Fatalf("exit %d; nothing was set: %s", code, stderr)
	}
	r := mayOK3990("true")
	r["SetAgentIndexRefs"] = mg3624Err("FORBIDDEN")
	_, stderr, code, _ = mg3624Run(t, "", r, args...)
	if code == 0 || !strings.Contains(stderr, note) {
		t.Fatalf("exit %d; the home was set before the index failure: %s", code, stderr)
	}
}

// Acceptance 5: a server without the field refuses the write as a mismatch (exit 2).
func TestAgentMayEditAnyTaskOlderServerRefusesTheWrite3990(t *testing.T) {
	for name, w := range mayWrites3990() {
		t.Run(name, func(t *testing.T) {
			field := map[string]string{"create": "createAgent", "update": "updateAgent"}[name]
			calls, stderr, code, _ := mg3624Run(t, "", map[string]string{w.op: `{"errors":[{"message":"Unknown argument \"mayEditAnyTask\" on field \"Mutation.` + field + `\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}},{"message":"Cannot query field \"mayEditAnyTask\" on type \"Agent\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`},
				with3990(w.args, "--may-edit-any-task")...)
			if code != exitcode.Usage || len(calls) != 1 || !strings.Contains(stderr, "mayEditAnyTask") {
				t.Fatalf("exit %d after %d request(s): %s", code, len(calls), stderr)
			}
		})
	}
}

func getResponses3990(may string) map[string]string {
	return map[string]string{"GetAgent": `{"data":{"agent":` + agentJSON + `}}`, "GetAgentLifecycle": `{"data":{"agent":{"id":"agt1","lifecycle":"LONG_LIVED"}}}`,
		"GetAgentContextCap": `{"data":{"agent":{"id":"agt1","contextCap":null}}}`, "GetAgentOpenTaskLimit": `{"data":{"agent":{"id":"agt1","openTaskLimit":1}}}`, getMay3990: may}
}

func TestAgentGetShowsMayEditAnyTask3990(t *testing.T) {
	for name, tc := range map[string]struct{ resp, text, json string }{
		"on":  {`{"data":{"agent":{"id":"agt1","mayEditAnyTask":true}}}`, "  may edit any task: true\n", `"mayEditAnyTask": true`},
		"off": {`{"data":{"agent":{"id":"agt1","mayEditAnyTask":false}}}`, "  may edit any task: false\n", `"mayEditAnyTask": false`},
		"old server": {`{"errors":[{"message":"Cannot query field \"mayEditAnyTask\" on type \"Agent\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`,
			"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, out, err := runTeamTask(t, getResponses3990(tc.resp), "agent", "get", "agt1")
			if err != nil {
				t.Fatal(err)
			}
			_, jout, err := runTeamTask(t, getResponses3990(tc.resp), "agent", "get", "agt1", "--json")
			if err != nil {
				t.Fatal(err)
			}
			if tc.text == "" {
				if strings.Contains(out, "may edit any task") || strings.Contains(jout, "mayEditAnyTask") {
					t.Fatalf("an older server's get leaves the field out:\n%s\n%s", out, jout)
				}
				if !strings.Contains(out, "open task limit: 1") {
					t.Fatalf("get must still show the rest:\n%s", out)
				}
				return
			}
			if !strings.Contains(out, tc.text) || !strings.Contains(jout, tc.json) {
				t.Fatalf("get:\n%s\n%s", out, jout)
			}
		})
	}
	if _, _, err := runTeamTask(t, getResponses3990(mg3624Err("FORBIDDEN")), "agent", "get", "agt1"); err == nil {
		t.Fatal("a refusal other than the unknown field must surface")
	}
}

// Split selection: no document an older server must keep answering names the field. Every
// .graphql document is scanned, so a new one is checked without being listed (#4004 F7): only an
// operation whose name says MayEditAnyTask may name it, itself or through a fragment.
func TestNoSharedAgentDocumentNamesMayEditAnyTask3990(t *testing.T) {
	files, err := filepath.Glob("../api/queries/*.graphql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no documents to scan: %v", err)
	}
	doc := &ast.QueryDocument{}
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := parser.ParseQuery(&ast.Source{Name: file, Input: string(body)})
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		doc.Operations = append(doc.Operations, parsed.Operations...)
		doc.Fragments = append(doc.Fragments, parsed.Fragments...)
	}
	// valueNames finds the setting as a key of an input object, at any depth.
	var valueNames func(*ast.Value) bool
	valueNames = func(v *ast.Value) bool {
		for _, child := range v.Children {
			if child.Name == "mayEditAnyTask" || valueNames(child.Value) {
				return true
			}
		}
		return false
	}
	var names func(ast.SelectionSet) bool
	names = func(set ast.SelectionSet) bool {
		for _, sel := range set {
			switch v := sel.(type) {
			case *ast.Field:
				if v.Name == "mayEditAnyTask" || v.Arguments.ForName("mayEditAnyTask") != nil || names(v.SelectionSet) {
					return true
				}
				for _, arg := range v.Arguments {
					if valueNames(arg.Value) {
						return true
					}
				}
			case *ast.InlineFragment:
				if names(v.SelectionSet) {
					return true
				}
			case *ast.FragmentSpread:
				frag := doc.Fragments.ForName(v.Name)
				if frag == nil {
					t.Fatalf("unknown fragment %s", v.Name)
				}
				if names(frag.SelectionSet) {
					return true
				}
			}
		}
		return false
	}
	var found int
	for _, op := range doc.Operations {
		if !names(op.SelectionSet) && op.VariableDefinitions.ForName("mayEditAnyTask") == nil {
			continue
		}
		// #3894: the waiting-task weight documents carry every other field on purpose, so one
		// write leaves nothing half changed; a server with the weight has the setting.
		// #4407: the weight-expression documents do the same, on a server that has the expression.
		if !strings.Contains(op.Name, "MayEditAnyTask") && !strings.Contains(op.Name, "WaitingTaskWeight") && !strings.Contains(op.Name, "WeightExpression") {
			t.Errorf("%s names mayEditAnyTask; a server older than #5902 would reject it", op.Name)
		}
		found++
	}
	if found == 0 {
		t.Fatal("the scan found no operation naming mayEditAnyTask, so it checks nothing")
	}
}

// cor:agt:050:09: the help names the four fields and promises no more.
func TestAgentMayEditAnyTaskHelp3990(t *testing.T) {
	wants := []string{
		"title, description, tags and references",
		"It never lets them assign, reassign, cancel, park or make ready a task, or set its priority or blockers",
		"Off by default",
		"not inherited from a base Agent",
		"only in the App the worker works in",
		"AGENT_MANAGEMENT_WORKER_SESSION_REFUSED",
	}
	for _, verb := range []string{"create", "update"} {
		_, out, err := runTeamTask(t, nil, "agent", verb, "--help")
		if err != nil {
			t.Fatal(err)
		}
		help := squash3605(out)
		for _, want := range wants {
			if !strings.Contains(help, want) {
				t.Errorf("agent %s --help lacks %q", verb, want)
			}
		}
		// Not built yet (hadron-server#6551): the help must not promise it.
		if strings.Contains(help, "same owner") {
			t.Errorf("agent %s --help states the same-owner rule, which the server does not enforce yet", verb)
		}
	}
	// #4004 F5: get uses the same phrase and the same four fields.
	_, got, err := runTeamTask(t, nil, "agent", "get", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if help := squash3605(got); !strings.Contains(help, "may edit any task, that is its title, description, tags and references") || strings.Contains(help, "other workers' tasks") {
		t.Errorf("agent get --help:\n%s", got)
	}
	doc := squash3605(agentic.Doc())
	i := strings.Index(doc, "`agent create|update --may-edit-any-task[=false]`")
	if i < 0 {
		t.Fatal("agentic-usage lacks the --may-edit-any-task entry")
	}
	entry := doc[i:min(len(doc), i+2500)]
	for _, want := range append(wants, "cor:agt:050:09", "`mayEditAnyTask`") {
		if !strings.Contains(entry, want) {
			t.Errorf("agentic-usage entry lacks %q", want)
		}
	}
}

// #4004 F2: any write that happened before a later request failed is reported, with or without a
// default chat home; a command whose first write failed says nothing.
func TestAgentUpdatePartialWriteNote4004(t *testing.T) {
	const note = "note: earlier changes in this command were already written before this failure; the remaining changes may not have been applied"
	ok := `{"data":{"updateAgent":` + agentJSON + `}}`
	set := `{"data":{"setAgentIndexRefs":` + agentJSON + `}}`
	const tasks = "hrn:node:acme.com:sys:tasks"
	for name, tc := range map[string]struct {
		responses map[string]string
		args      []string
		want      bool
	}{
		"fields then index": {map[string]string{"UpdateAgent": ok, "SetAgentIndexRefs": mg3624Err("FORBIDDEN")},
			[]string{"--name", "N", "--tasks-index", tasks}, true},
		"set then clear": {map[string]string{"SetAgentIndexRefs": set, "ClearAgentProcessesIndex": mg3624Err("FORBIDDEN")},
			[]string{"--tasks-index", tasks, "--processes-index", ""}, true},
		"clear then clear": {map[string]string{"ClearAgentTasksIndex": set, "ClearAgentProcessesIndex": mg3624Err("FORBIDDEN")},
			[]string{"--tasks-index", "", "--processes-index", ""}, true},
		"first write refused": {map[string]string{"UpdateAgent": mg3624Err("FORBIDDEN")},
			[]string{"--name", "N", "--tasks-index", tasks}, false},
		"index alone refused": {map[string]string{"SetAgentIndexRefs": mg3624Err("FORBIDDEN")},
			[]string{"--tasks-index", tasks}, false},
	} {
		t.Run(name, func(t *testing.T) {
			_, stderr, code, _ := mg3624Run(t, "", tc.responses, append([]string{"agent", "update", "agt1"}, tc.args...)...)
			if code != exitcode.Forbidden {
				t.Fatalf("exit %d, want %d: %s", code, exitcode.Forbidden, stderr)
			}
			if got := strings.Contains(stderr, note); got != tc.want {
				t.Fatalf("note shown = %t, want %t: %s", got, tc.want, stderr)
			}
		})
	}
}

// #4004 F9: the Agent exists when the install after a create fails, so it is still printed with
// the setting the server returned.
func TestAgentCreateMayEditAnyTaskInstallFails4004(t *testing.T) {
	r := mayOK3990("true")
	r["InstallAgentIntoApp"] = mg3624Err("FORBIDDEN")
	calls, out, err := runTeamTask(t, r, "agent", "create", "--name", "Engineer", "--may-edit-any-task",
		"--install-into", "hrn:app:acme.com:eng-team", "--json")
	if code := exitCodeFor(err); code != exitcode.Forbidden {
		t.Fatalf("exit %d, want %d: %v", code, exitcode.Forbidden, err)
	}
	if len(*calls) != 2 {
		t.Fatalf("want the create then the install, got %v", *calls)
	}
	for _, want := range []string{`"mayEditAnyTask": true`, `"status": "failed"`, `"id": "agt1"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("the created agent must still be printed with %s:\n%s", want, out)
		}
	}
}

// #4004 F9: no Agent from the first read is not found, and nothing else is asked.
func TestAgentGetNoAgentAsksNothingElse4004(t *testing.T) {
	calls, out, err := runTeamTask(t, map[string]string{"GetAgent": `{"data":{"agent":null}}`}, "agent", "get", "agt1")
	if code := exitCodeFor(err); code != exitcode.NotFound {
		t.Fatalf("exit %d, want %d: %v", code, exitcode.NotFound, err)
	}
	if len(*calls) != 1 || out != "" {
		t.Fatalf("want one read and no output, got %v: %q", *calls, out)
	}
}

// #4004 F9: the read of the bound session is advisory (#914). When it fails, the write still
// carries the session and the server decides; it is never sent as the person.
func TestAgentMayEditAnyTaskSessionReadFails4004(t *testing.T) {
	r := mayOK3990("true")
	r["GetBoundSessionEnd"] = mg3624Err("INTERNAL_SERVER_ERROR")
	calls, stderr, code, _ := mg3624Run(t, "ok", r, "agent", "update", "agt1", "--may-edit-any-task")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if got := mg3624Only(t, calls, updateMay3990).Session; got != "s-new" {
		t.Fatalf("sent session %q, want s-new", got)
	}
}

// #4004: everything was written when only printing the result fails, so there is no partial-write
// note.
func TestAgentUpdateUnprintableResultPrintsNoNote4004(t *testing.T) {
	r := map[string]string{"UpdateAgent": `{"data":{"updateAgent":` + agentJSON + `}}`}
	url, _ := mgHeaderServer1503(t, r)
	teamGitDir(t)
	f, _ := testFactory(t)
	var errOut bytes.Buffer
	f.IOStreams.Out, f.IOStreams.ErrOut = brokenWriter4004{}, &errOut
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", url, "agent", "update", "agt1", "--name", "N", "--json"})
	root.SetOut(f.IOStreams.Out)
	root.SetErr(&errOut)
	if err := root.Execute(); err == nil {
		t.Fatal("a result that cannot be printed must fail the command")
	}
	if strings.Contains(errOut.String(), "already written") {
		t.Fatalf("nothing is left unapplied: %s", errOut.String())
	}
}

type brokenWriter4004 struct{}

func (brokenWriter4004) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }
