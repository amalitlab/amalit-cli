package cmd

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#3928: `node match-paths` over Query.matchPaths (hadron-server#589). The
// server judges the patterns, the order, access and the limits; the command
// renders its answer and refuses locally only an empty list and more than 1000
// paths.

const matchMemory3928 = "hrn:mem:acme.com:kb"

const matchOK3928 = `{"data":{"matchPaths":{"matches":[
{"urn":"hrn:node:acme.com:kb:review:dart","loc":"review:dart","name":"Dart","patterns":["**/*.dart"],
 "appliesWhen":{"changedPathGlobs":["**/*.dart"],"other":1},"inheritedFrom":null},
{"urn":"hrn:node:acme.com:base:review:go","loc":"review:go","name":"Go","patterns":["**/*.go","*.mod"],
 "appliesWhen":{"changedPathGlobs":["**/*.go","*.mod"]},"inheritedFrom":{"agentId":"a1","agentUrn":"hrn:agent:acme.com:base"}}],
"skipped":[{"urn":"hrn:node:acme.com:kb:bad","loc":"bad","reason":"changedPathGlobs is not a list of strings"}]}}}`

func runMatchPaths3928(t *testing.T, response, stdin string, args ...string) (map[string]json.RawMessage, string, error) {
	t.Helper()
	gql, captured := captureGraphQL(t, map[string]string{"MatchPaths": response})
	f, out := testFactory(t)
	f.IOStreams.In = strings.NewReader(stdin)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"node", "match-paths"}, args...), "--server", gql.URL))
	err := root.Execute()
	var vars map[string]json.RawMessage
	if raw, ok := captured["MatchPaths"]; ok {
		if e := json.Unmarshal(raw, &vars); e != nil {
			t.Fatal(e)
		}
	}
	return vars, out.String(), err
}

func TestNodeMatchPathsWire3928(t *testing.T) {
	for _, tc := range []struct {
		name, stdin, keys, paths string
		args                     []string
	}{
		{"args", "", "memoryRef,paths", `["lib/a/b.dart","README.md"]`,
			[]string{"-m", "acme.com::kb", "lib/a/b.dart", "README.md"}},
		{"stdin", "lib/a/b.dart\r\n\nREADME.md\n", "memoryRef,paths", `["lib/a/b.dart","README.md"]`,
			[]string{"-m", matchMemory3928, "-"}},
		{"parent", "", "memoryRef,parentRel,paths", `["a"]`,
			[]string{"-m", matchMemory3928, "--parent", "review", "a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vars, _, err := runMatchPaths3928(t, matchOK3928, tc.stdin, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			if got := keys1058(vars); got != tc.keys {
				t.Errorf("keys = %q, want %q", got, tc.keys)
			}
			if string(vars["paths"]) != tc.paths || string(vars["memoryRef"]) != `"`+matchMemory3928+`"` {
				t.Errorf("vars = %s %s", vars["memoryRef"], vars["paths"])
			}
		})
	}
}

func TestNodeMatchPathsJSON3928(t *testing.T) {
	_, out, err := runMatchPaths3928(t, matchOK3928, "", "-m", matchMemory3928, "a", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	const w = `{"matches":[
{"urn":"hrn:node:acme.com:kb:review:dart","loc":"review:dart","name":"Dart","patterns":["**/*.dart"],
 "appliesWhen":{"changedPathGlobs":["**/*.dart"],"other":1}},
{"urn":"hrn:node:acme.com:base:review:go","loc":"review:go","name":"Go","patterns":["**/*.go","*.mod"],
 "appliesWhen":{"changedPathGlobs":["**/*.go","*.mod"]},"inheritedFrom":{"agentId":"a1","agentUrn":"hrn:agent:acme.com:base"}}],
"skipped":[{"urn":"hrn:node:acme.com:kb:bad","loc":"bad","reason":"changedPathGlobs is not a list of strings"}]}`
	if e := json.Unmarshal([]byte(out), &got); e != nil {
		t.Fatalf("%v: %q", e, out)
	}
	if e := json.Unmarshal([]byte(w), &want); e != nil {
		t.Fatal(e)
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) {
		t.Errorf("json = %s\nwant   %s", a, b)
	}
}

func TestNodeMatchPathsEmptyJSONArrays3928(t *testing.T) {
	_, out, err := runMatchPaths3928(t, `{"data":{"matchPaths":{"matches":[],"skipped":[]}}}`, "", "-m", matchMemory3928, "a", "--json")
	if err != nil {
		t.Fatal(err)
	}
	compact := strings.Join(strings.Fields(out), "")
	if compact != `{"matches":[],"skipped":[]}` {
		t.Errorf("out = %q", out)
	}
}

func TestNodeMatchPathsText3928(t *testing.T) {
	_, out, err := runMatchPaths3928(t, matchOK3928, "", "-m", matchMemory3928, "a")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"review:dart", "**/*.go, *.mod", "hrn:agent:acme.com:base",
		"skipped", "bad", "changedPathGlobs is not a list of strings"} {
		if !strings.Contains(out, want) {
			t.Errorf("out lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "review:dart") > strings.Index(out, "review:go") {
		t.Errorf("server order not kept:\n%s", out)
	}
	_, out, err = runMatchPaths3928(t, `{"data":{"matchPaths":{"matches":[],"skipped":[]}}}`, "", "-m", matchMemory3928, "a")
	if err != nil || !strings.Contains(out, "no matching nodes") || strings.Contains(out, "skipped") {
		t.Errorf("empty: err=%v out=%q", err, out)
	}
}

func TestNodeMatchPathsLocalRefusals3928(t *testing.T) {
	many := strings.Repeat("a\n", 1001)
	for _, tc := range []struct {
		name, stdin, rule string
		args              []string
	}{
		{"no paths", "", "at least one path", []string{"-m", matchMemory3928}},
		{"empty stdin", "\n", "at least one path", []string{"-m", matchMemory3928, "-"}},
		{"too many", many, "at most 1000", []string{"-m", matchMemory3928, "-"}},
		{"no memory", "", "--memory", []string{"a"}},
		{"dash twice", "a\n", "once", []string{"-m", matchMemory3928, "-", "-"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vars, _, err := runMatchPaths3928(t, matchOK3928, tc.stdin, tc.args...)
			if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), tc.rule) {
				t.Fatalf("err = %v", err)
			}
			if vars != nil {
				t.Errorf("sent %v", vars)
			}
		})
	}
	// Exactly 1000 is sent.
	vars, _, err := runMatchPaths3928(t, matchOK3928, strings.Repeat("a\n", 1000), "-m", matchMemory3928, "-")
	var sent []string
	if err != nil || json.Unmarshal(vars["paths"], &sent) != nil || len(sent) != 1000 {
		t.Errorf("1000 paths: err=%v sent=%s", err, strconv.Itoa(len(sent)))
	}
}

// Unreadable and unknown memories get the server's one refusal; so does an
// unqualified memory URN, whose rule the server names.
func TestNodeMatchPathsServerRefusals3928(t *testing.T) {
	for _, tc := range []struct {
		code, msg string
		exit      int
	}{
		{"MEMORY_NOT_FOUND", "Memory not found", exitcode.NotFound},
		{"BAD_USER_INPUT", "a fully qualified memory URN is required", exitcode.Usage},
	} {
		_, out, err := runMatchPaths3928(t, `{"errors":[{"message":"`+tc.msg+`","extensions":{"code":"`+tc.code+`"}}]}`,
			"", "-m", "kb", "a")
		if err == nil || exitCodeFor(err) != tc.exit || !strings.Contains(err.Error(), tc.msg) || out != "" {
			t.Errorf("%s: err=%v out=%q", tc.code, err, out)
		}
	}
}

// cli#4232: review follow-ups to cli#3928, each pinned red on the #4226 head.

// A --parent that is empty or whitespace is refused here, before any request:
// the server refuses it too, and an omitted flag is how to search the whole memory.
func TestNodeMatchPathsParentBlank4232(t *testing.T) {
	for _, p := range []string{"", "   "} {
		vars, _, err := runMatchPaths3928(t, matchOK3928, "", "-m", matchMemory3928, "--parent", p, "a")
		if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "--parent") ||
			!strings.Contains(err.Error(), "omit") {
			t.Errorf("parent %q: err = %v", p, err)
		}
		if vars != nil {
			t.Errorf("parent %q: sent %v", p, vars)
		}
	}
	// A real value is sent, and the value itself is asserted, not only its key.
	vars, _, err := runMatchPaths3928(t, matchOK3928, "", "-m", matchMemory3928, "--parent", "review", "a")
	if err != nil || string(vars["parentRel"]) != `"review"` {
		t.Errorf("parentRel = %s err=%v", vars["parentRel"], err)
	}
}

func TestNodeMatchPathsTextURN4232(t *testing.T) {
	_, out, err := runMatchPaths3928(t, matchOK3928, "", "-m", matchMemory3928, "a")
	if err != nil {
		t.Fatal(err)
	}
	// An inherited row keeps its base address, not the searched memory's.
	for _, want := range []string{"URN", "hrn:node:acme.com:kb:review:dart", "hrn:node:acme.com:base:review:go"} {
		if !strings.Contains(out, want) {
			t.Errorf("out lacks %q:\n%s", want, out)
		}
	}
}

func TestNodeMatchPathsStdinAndMemory4232(t *testing.T) {
	// Whitespace-only stdin lines are skipped; other lines go through unchanged.
	vars, _, err := runMatchPaths3928(t, matchOK3928, "a b \n   \n\t\n c\r\n", "-m", matchMemory3928, "-")
	if err != nil || string(vars["paths"]) != `["a b "," c"]` {
		t.Errorf("paths = %s err=%v", vars["paths"], err)
	}
	// A whitespace-only argument is still sent as given: the server rules.
	vars, _, err = runMatchPaths3928(t, matchOK3928, "", "-m", matchMemory3928, " ")
	if err != nil || string(vars["paths"]) != `[" "]` {
		t.Errorf("arg paths = %s err=%v", vars["paths"], err)
	}
	// A padded -m is sent trimmed.
	vars, _, err = runMatchPaths3928(t, matchOK3928, "", "-m", "  "+matchMemory3928+"\t", "a")
	if err != nil || string(vars["memoryRef"]) != `"`+matchMemory3928+`"` {
		t.Errorf("memoryRef = %s err=%v", vars["memoryRef"], err)
	}
	// Arguments mixed with "-": order kept, arguments first-come.
	vars, _, err = runMatchPaths3928(t, matchOK3928, "s1\ns2\n", "-m", matchMemory3928, "a1", "-", "a2")
	if err != nil || string(vars["paths"]) != `["a1","s1","s2","a2"]` {
		t.Errorf("mixed paths = %s err=%v", vars["paths"], err)
	}
}

type failingReader4232 struct{}

func (failingReader4232) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestNodeMatchPathsStdinErrors4232(t *testing.T) {
	// A line over the 64 KB scanner limit is the caller's input: exit 2.
	vars, _, err := runMatchPaths3928(t, matchOK3928, strings.Repeat("x", 70*1024)+"\n", "-m", matchMemory3928, "-")
	if err == nil || exitCodeFor(err) != exitcode.Usage || vars != nil {
		t.Errorf("long line: err=%v sent=%v", err, vars)
	}
	// Any other read error is not the caller's input: exit 1.
	gql, captured := captureGraphQL(t, map[string]string{"MatchPaths": matchOK3928})
	f, _ := testFactory(t)
	f.IOStreams.In = failingReader4232{}
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "match-paths", "-m", matchMemory3928, "-", "--server", gql.URL})
	err = root.Execute()
	if err == nil || exitCodeFor(err) != exitcode.Error || !strings.Contains(err.Error(), "boom") {
		t.Errorf("read error: err=%v", err)
	}
	if _, sent := captured["MatchPaths"]; sent {
		t.Error("sent after a read error")
	}
}

func TestNodeMatchPathsTerminalHint4232(t *testing.T) {
	run := func(tty bool, args ...string) string {
		gql, _ := captureGraphQL(t, map[string]string{"MatchPaths": matchOK3928})
		f, _ := testFactory(t)
		errOut := &strings.Builder{}
		if tty {
			io, _, _ := output.TestTTY("a\n")
			io.ErrOut = errOut
			f.IOStreams = io
		} else {
			f.IOStreams.In = strings.NewReader("a\n")
			f.IOStreams.ErrOut = errOut
		}
		root := NewRootCmd(f)
		root.SetArgs(append(append([]string{"node", "match-paths", "-m", matchMemory3928}, args...), "--server", gql.URL))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return errOut.String()
	}
	if got := run(true, "-"); !strings.Contains(got, "reading paths from stdin") || !strings.Contains(got, "Ctrl-D") {
		t.Errorf("tty hint = %q", got)
	}
	if got := run(false, "-"); got != "" {
		t.Errorf("piped stdin hint = %q", got)
	}
	if got := run(true, "a"); got != "" {
		t.Errorf("no dash, hint = %q", got)
	}
}

// Skipped nodes alone: the table of matches says there are none, then lists them.
func TestNodeMatchPathsSkippedOnlyText4232(t *testing.T) {
	_, out, err := runMatchPaths3928(t, `{"data":{"matchPaths":{"matches":[],"skipped":[{"urn":"hrn:node:acme.com:kb:bad","loc":"bad","reason":"nope"}]}}}`,
		"", "-m", matchMemory3928, "a")
	if err != nil || !strings.Contains(out, "no matching nodes") || !strings.Contains(out, "skipped, unusable patterns (1)") ||
		!strings.Contains(out, "bad: nope") {
		t.Errorf("err=%v out=%q", err, out)
	}
}

// A null entry in either list is a malformed answer, never a partial success.
func TestNodeMatchPathsNilEntries4232(t *testing.T) {
	for _, body := range []string{
		`{"data":{"matchPaths":{"matches":[null],"skipped":[]}}}`,
		`{"data":{"matchPaths":{"matches":[],"skipped":[null]}}}`,
	} {
		_, out, err := runMatchPaths3928(t, body, "", "-m", matchMemory3928, "a")
		if err == nil || exitCodeFor(err) != exitcode.Error || out != "" {
			t.Errorf("%s: err=%v out=%q", body, err, out)
		}
	}
}
