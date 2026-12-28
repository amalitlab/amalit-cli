package cmd

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// cli#4533 (widening of #3927, hadron-server#6948): `node update` (single, --data-merge and batch), `edge update`,
// `node merge` and `memory merge` show the edge.create.reverse-exists warning the server now answers with, as
// `edge add` does: one stderr line after the unchanged receipt, and a `warnings` array under --json. A server that
// sends none leaves stdout text, stderr and the exit code as they were.

const nodeJSON4533 = `{"id":"n1","memoryId":"mem1","loc":"x","name":"X","nodeType":"info","tags":[],"updatedAt":"2026-06-14T00:00:00Z"}`

// writerCase4533 is one of the four commands against a fake server: the operations it needs answered, the mutation's
// response key, and the answer body that key gets.
type writerCase4533 struct {
	name   string
	args   []string
	key    string // the mutation's response key, which the warning's path names
	answer string // the mutation's data, without extensions
	op     string // the mutation's operation name
	ops    map[string]string
}

func writerCases4533() []writerCase4533 {
	resolve := `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`
	getNode := `{"data":{"node":` + nodeJSON4533 + `}}`
	return []writerCase4533{
		{"node update", []string{"node", "update", "hrn:node:acme.com:kb:x", "--name", "X"}, "updateNode", nodeJSON4533, "UpdateNode",
			map[string]string{"ResolveUrn": resolve, "GetNode": getNode}},
		{"node update --data-merge", []string{"node", "update", "hrn:node:acme.com:kb:x", "--data-merge", `{"x":1}`}, "updateNodeData", nodeJSON4533, "UpdateNodeData",
			map[string]string{"ResolveUrn": resolve, "GetNode": getNode}},
		{"node update-batch", []string{"node", "update-batch", "hrn:node:acme.com:kb:x", "--type", "info", "--reason", "r"}, "updateNodes",
			`{"dryRun":false,"results":[` + row4068("hrn:node:acme.com:kb:x", "UPDATED", `"reason":null,"revision":2`) + `]}`, "UpdateNodes", nil},
		{"edge update", []string{"edge", "update", "e1", "--name", "contrasts-with"}, "updateEdge", edgeWithSeq("3"), "UpdateEdgeMarked", nil},
		{"node merge", []string{"node", "merge", "hrn:node:acme.com:kb:x", "--into", "hrn:node:acme.com:kb:y", "--yes"}, "mergeNodes",
			`{"node":` + nodeJSON4533 + `,"mergedNodeId":"n2"}`, "MergeNodes", map[string]string{"ResolveUrn": resolve}},
		{"memory merge", []string{"memory", "merge", "acme.com:old", "--into", "acme.com:kb", "--yes"}, "mergeMemories", mergedMemoryJSON, "MergeMemories", nil},
	}
}

func runWriter4533(t *testing.T, c writerCase4533, extensions string, extra ...string) (stdout, stderr string, err error) {
	t.Helper()
	s := newOpServer(t, func(op string) (int, string) {
		if op == c.op {
			body := `{"data":{"` + c.key + `":` + c.answer + `}`
			if extensions != "" {
				body += `,"extensions":` + extensions
			}
			return 200, body + `}`
		}
		if a, ok := c.ops[op]; ok {
			return 200, a
		}
		return 0, ""
	})
	f, out := testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs(append(append(append([]string{}, c.args...), extra...), "--server", s.url))
	err = root.Execute()
	return out.String(), errOut.String(), err
}

func warned4533(key string) string { return `{"warnings":[` + reverseWarning3927(key) + `]}` }

func TestTheWritersPrintTheReverseLinkWarning4533(t *testing.T) {
	for _, c := range writerCases4533() {
		t.Run(c.name, func(t *testing.T) {
			plainOut, plainErr, err := runWriter4533(t, c, "")
			if err != nil || plainErr != "" {
				t.Fatalf("baseline: err=%v stderr=%q", err, plainErr)
			}
			out, stderr, err := runWriter4533(t, c, warned4533(c.key))
			if err != nil {
				t.Fatalf("a warned write still exits 0: %v", err)
			}
			if out != plainOut {
				t.Errorf("stdout changed:\n%s\nvs\n%s", out, plainOut)
			}
			if !strings.Contains(stderr, "warning: ["+reverseCode3927+"] "+reverseText3927) || !strings.Contains(stderr, reverseURN3927) {
				t.Errorf("stderr must carry the code, the text and the existing link's URN: %q", stderr)
			}
			if strings.Count(stderr, "warning:") != 1 {
				t.Errorf("one warning, one line: %q", stderr)
			}
		})
	}
}

func TestTheWritersJSONCarriesTheWarning4533(t *testing.T) {
	for _, c := range writerCases4533() {
		t.Run(c.name, func(t *testing.T) {
			out, _, err := runWriter4533(t, c, warned4533(c.key), "--json")
			if err != nil {
				t.Fatal(err)
			}
			var m struct {
				Warnings []struct {
					Code    string  `json:"code"`
					Text    string  `json:"text"`
					EdgeURN *string `json:"edgeUrn"`
				} `json:"warnings"`
			}
			if err := json.Unmarshal([]byte(out), &m); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if len(m.Warnings) != 1 || m.Warnings[0].Code != reverseCode3927 || m.Warnings[0].Text != reverseText3927 || m.Warnings[0].EdgeURN == nil || *m.Warnings[0].EdgeURN != reverseURN3927 {
				t.Fatalf("warnings: %+v\n%s", m.Warnings, out)
			}
		})
	}
}

// A server that sends none (an older one included): nothing on stderr, exit 0, and --json byte-identical to
// what the command printed before (no `warnings` key at all).
func TestTheWritersWithNoWarningLeaveOutputAndExitAlone4533(t *testing.T) {
	for _, c := range writerCases4533() {
		t.Run(c.name, func(t *testing.T) {
			for name, ext := range map[string]string{"no extensions": "", "empty list": `{"warnings":[]}`, "another mutation's warning": warned4533("createEdge")} {
				out, stderr, err := runWriter4533(t, c, ext, "--json")
				if err != nil || stderr != "" {
					t.Fatalf("%s: err=%v stderr=%q", name, err, stderr)
				}
				var m map[string]json.RawMessage
				if err := json.Unmarshal([]byte(out), &m); err != nil {
					t.Fatal(err)
				}
				if _, ok := m["warnings"]; ok {
					t.Errorf("%s: no warning, so no warnings key: %s", name, out)
				}
			}
		})
	}
}

// Server text reaches the terminal only through the sanitiser, as for edge add.
func TestTheWritersSanitiseTheWarningText4533(t *testing.T) {
	hostile := `{"warnings":[{"path":"KEY","code":"edge.create.reverse-exists","text":"bad\u001b[31mtext\nforged: line","edgeUrn":"hrn:edge:x\u001b]0;pwned\u0007"}]}`
	for _, c := range writerCases4533() {
		t.Run(c.name, func(t *testing.T) {
			_, stderr, err := runWriter4533(t, c, strings.Replace(hostile, "KEY", c.key, 1))
			if err != nil {
				t.Fatal(err)
			}
			if strings.ContainsAny(stderr, "\x1b\x07") || strings.Count(stderr, "\n") != 1 {
				t.Errorf("a control character or a forged line reached stderr: %q", stderr)
			}
		})
	}
}

// Other advice on a node write keeps to stderr (cli#1142): only the reverse-link warning joins --json.
func TestNodeWriterJSONCarriesOnlyTheReverseLinkWarning4533(t *testing.T) {
	c := writerCases4533()[0]
	other := `{"path":"updateNode","code":"node.write.task-used-missing","text":"name a task"}`
	ext := `{"warnings":[` + other + `,` + reverseWarning3927("updateNode") + `]}`
	out, stderr, err := runWriter4533(t, c, ext, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Warnings []struct{ Code string } `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Warnings) != 1 || m.Warnings[0].Code != reverseCode3927 || strings.Contains(out, "task-used-missing") {
		t.Errorf("--json must carry the reverse-link warning alone: %s", out)
	}
	if strings.Count(stderr, "warning:") != 2 {
		t.Errorf("stderr keeps both: %q", stderr)
	}
}

// cli#4606, the one failed-command rule: advice on a write that COMMITTED is shown even when the command then
// fails. Every writer, with a receipt that cannot be written (stdout broken) in both modes: stderr still carries
// the warning and the command still fails.
func TestTheWritersShowTheWarningWhenTheCommandFailsAfterTheWrite4606(t *testing.T) {
	for _, c := range writerCases4533() {
		for _, mode := range [][]string{nil, {"--json"}} {
			t.Run(c.name+fmt.Sprint(mode), func(t *testing.T) {
				s := newOpServer(t, func(op string) (int, string) {
					if op == c.op {
						return 200, `{"data":{"` + c.key + `":` + c.answer + `},"extensions":` + warned4533(c.key) + `}`
					}
					if a, ok := c.ops[op]; ok {
						return 200, a
					}
					return 0, ""
				})
				f, _ := testFactory(t)
				errOut := &strings.Builder{}
				f.IOStreams.Out, f.IOStreams.ErrOut = brokenWriter3927{}, errOut
				root := NewRootCmd(f)
				root.SetArgs(append(append(append([]string{}, c.args...), mode...), "--server", s.url))
				if err := root.Execute(); err == nil {
					t.Fatal("a receipt that cannot be written must still fail the command")
				}
				if strings.Count(errOut.String(), "warning: ["+reverseCode3927+"]") != 1 {
					t.Errorf("the committed write's warning must reach stderr once: %q", errOut.String())
				}
			})
		}
	}
}

// A batch that committed some nodes and then reports a failed entry exits non-zero: its warning is still on
// stderr and in --json (the same rule, through the exit code rather than an error).
func TestUpdateBatchPartialFailureKeepsTheWarning4606(t *testing.T) {
	c := writerCases4533()[2]
	c.answer = `{"dryRun":false,"results":[` + row4068("hrn:node:acme.com:kb:x", "UPDATED", `"reason":null,"revision":2`) + `,` +
		row4068("hrn:node:acme.com:kb:z", "FAILED", `"reason":"boom","revision":null`) + `]}`
	c.args = []string{"node", "update-batch", "hrn:node:acme.com:kb:x", "hrn:node:acme.com:kb:z", "--type", "info", "--reason", "r"}
	out, stderr, err := runWriter4533(t, c, warned4533(c.key), "--json")
	if err == nil {
		t.Fatalf("a failed entry exits non-zero: %s", out)
	}
	if strings.Count(stderr, "warning: ["+reverseCode3927+"]") != 1 || !strings.Contains(out, `"warnings"`) {
		t.Errorf("stderr=%q json=%s", stderr, out)
	}
}

// One filter (cli#4606): stderr gets every code of the command's own mutation, --json the reverse-link warnings
// of the same mutation; a warning filed under another response key reaches neither. Same on all six writers.
func TestTheWritersFilterStderrAndJSONByTheSameRule4606(t *testing.T) {
	for _, c := range writerCases4533() {
		t.Run(c.name, func(t *testing.T) {
			other := `{"path":"` + c.key + `","code":"node.write.task-used-missing","text":"name a task"}`
			foreign := `{"path":"someOtherField","code":"edge.create.reverse-exists","text":"foreign","edgeUrn":"hrn:edge:foreign"}`
			ext := `{"warnings":[` + other + `,` + reverseWarning3927(c.key) + `,` + foreign + `]}`
			out, stderr, err := runWriter4533(t, c, ext, "--json")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(stderr+out, "foreign") {
				t.Errorf("a warning of another response key leaked: %q %s", stderr, out)
			}
			if strings.Count(stderr, "warning:") != 2 || !strings.Contains(stderr, "task-used-missing") {
				t.Errorf("stderr must carry every code of the writer's own mutation: %q", stderr)
			}
			var m struct {
				Warnings []struct{ Code string } `json:"warnings"`
			}
			if err := json.Unmarshal([]byte(out), &m); err != nil {
				t.Fatal(err)
			}
			if len(m.Warnings) != 1 || m.Warnings[0].Code != reverseCode3927 {
				t.Errorf("--json carries the reverse-link warning alone: %s", out)
			}
		})
	}
}

// The same warning sunk twice in one command shows once, on stderr and in --json.
func TestTheWritersShowADuplicateWarningOnce4606(t *testing.T) {
	for _, c := range writerCases4533() {
		t.Run(c.name, func(t *testing.T) {
			w := reverseWarning3927(c.key)
			out, stderr, err := runWriter4533(t, c, `{"warnings":[`+w+`,`+w+`]}`, "--json")
			if err != nil {
				t.Fatal(err)
			}
			var m struct {
				Warnings []struct{ Code string } `json:"warnings"`
			}
			if err := json.Unmarshal([]byte(out), &m); err != nil {
				t.Fatal(err)
			}
			if len(m.Warnings) != 1 || strings.Count(stderr, "warning:") != 1 {
				t.Errorf("one warning, once: stderr=%q json=%s", stderr, out)
			}
		})
	}
}

// The sanitiser also holds in --json mode: stderr (the terminal) is clean, and the JSON is valid and carries
// the server's text as sent, escaped by encoding/json.
func TestTheWritersSanitiseTheWarningTextInJSONMode4606(t *testing.T) {
	hostile := `{"warnings":[{"path":"KEY","code":"edge.create.reverse-exists","text":"bad\u001b[31mtext\nforged: line","edgeUrn":"hrn:edge:x\u001b]0;pwned\u0007"}]}`
	for _, c := range writerCases4533() {
		t.Run(c.name, func(t *testing.T) {
			out, stderr, err := runWriter4533(t, c, strings.Replace(hostile, "KEY", c.key, 1), "--json")
			if err != nil {
				t.Fatal(err)
			}
			if strings.ContainsAny(stderr, "\x1b\x07") || strings.Count(stderr, "\n") != 1 {
				t.Errorf("a control character or a forged line reached stderr: %q", stderr)
			}
			if strings.ContainsAny(out, "\x1b\x07") || !json.Valid([]byte(out)) || !strings.Contains(out, `"warnings"`) {
				t.Errorf("--json must stay valid JSON, carry the warning, with the controls escaped: %q", out)
			}
		})
	}
}

// "Byte-identical": with no warning the --json bytes equal those of a server that sent none at all, for every
// way of sending none, not only the absent key.
func TestTheWritersWithNoWarningPrintIdenticalBytes4606(t *testing.T) {
	for _, c := range writerCases4533() {
		t.Run(c.name, func(t *testing.T) {
			base, _, err := runWriter4533(t, c, "", "--json")
			if err != nil {
				t.Fatal(err)
			}
			for name, ext := range map[string]string{"empty list": `{"warnings":[]}`, "another key": warned4533("createEdge"), "unknown extensions": `{"other":1}`} {
				out, _, err := runWriter4533(t, c, ext, "--json")
				if err != nil || out != base {
					t.Errorf("%s: err=%v bytes differ:\n%s\nvs\n%s", name, err, out, base)
				}
			}
		})
	}
}
