package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4618 (cor:dmo:060:01, hadron-server#9155): `memory remote-images get|set`, the memory's authored
// remote-images switch. Gate: Xabat's CHECKED on the issue. The conditions are pinned here: `default` sends an explicit
// null, `on` true, `off` false, a missing word sends nothing; --dry-run sends no mutation; refusals are printed as sent;
// `on` says what it does; `get` prints unreadable for a null.

const (
	readOp4618  = "MemoryRemoteImagesRead"
	writeOp4618 = "SetMemoryAuthoredRemoteImages"
	memID4618   = "0800844cdfacc1ce9a0291cfe49cf14d"
	memURN4618  = "ama:mem:acme.com:kb"
)

func state4618(enabled, isSet bool) string {
	b := func(v bool) string {
		if v {
			return "true"
		}
		return "false"
	}
	return `{"enabled":` + b(enabled) + `,"isSet":` + b(isSet) + `}`
}

func read4618(state string) string {
	return `{"data":{"memory":{"id":"` + memID4618 + `","urn":"` + memURN4618 + `","authoredRemoteImages":` + state + `}}}`
}

func write4618(state string) string {
	return `{"data":{"setMemoryAuthoredRemoteImages":{"id":"` + memID4618 + `","urn":"` + memURN4618 + `","authoredRemoteImages":` + state + `}}}`
}

func refusal4618(code, msg string) string {
	return `{"errors":[{"message":"` + msg + `","extensions":{"code":"` + code + `"}}],"data":null}`
}

// run4618 runs `amalit memory remote-images <args>` against a fake server answering the two operations, and returns stdout,
// stderr, the variables the fake saw per operation (raw JSON) and the error.
func run4618(t *testing.T, responses map[string]string, args ...string) (string, string, map[string]json.RawMessage, error) {
	t.Helper()
	gql, captured := captureGraphQL(t, responses)
	f, out, errOut := testFactoryTTY(t, "")
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"memory", "remote-images"}, args...), "--server", gql.URL))
	err := root.Execute()
	return out.String(), errOut.String(), captured, err
}

// The wire: `enabled` is on the variables as true, false or an explicit null, never left out. A regenerated client that adds
// omitempty to the variable turns the `default` row red (the server refuses an omitted argument as BAD_USER_INPUT).
func TestSetRemoteImagesVariables4618(t *testing.T) {
	for word, want := range map[string]string{"on": `"enabled":true`, "off": `"enabled":false`, "default": `"enabled":null`} {
		t.Run(word, func(t *testing.T) {
			_, _, captured, err := run4618(t, map[string]string{
				readOp4618:  read4618(state4618(false, false)),
				writeOp4618: write4618(state4618(word == "on", word != "default")),
			}, "set", memID4618, word, "--json")
			if err != nil {
				t.Fatal(err)
			}
			raw, ok := captured[writeOp4618]
			if !ok {
				t.Fatalf("no mutation sent for %q", word)
			}
			compact := strings.ReplaceAll(string(raw), " ", "")
			if !strings.Contains(compact, want) {
				t.Errorf("variables for %q = %s, want %s on the wire", word, raw, want)
			}
			var vars map[string]json.RawMessage
			if err := json.Unmarshal(raw, &vars); err != nil {
				t.Fatal(err)
			}
			if _, present := vars["enabled"]; !present {
				t.Errorf("enabled is left out for %q: %s", word, raw)
			}
			if string(vars["ref"]) != `"`+memID4618+`"` {
				t.Errorf("ref = %s", vars["ref"])
			}
		})
	}
}

// A missing word, a wrong word, too many words: exit 2 and nothing sent, and the typed word is not echoed (noecho).
func TestSetRemoteImagesUsageSendsNothing4618(t *testing.T) {
	for name, args := range map[string][]string{
		"missing word":  {"set", memID4618},
		"no arguments":  {"set"},
		"a wrong word":  {"set", memID4618, "sometimes-zz9"},
		"wrong case":    {"set", memID4618, "ON"},
		"an empty word": {"set", memID4618, ""},
		"extra word":    {"set", memID4618, "on", "off"},
	} {
		t.Run(name, func(t *testing.T) {
			out, errOut, captured, err := run4618(t, map[string]string{readOp4618: read4618(state4618(false, false)), writeOp4618: write4618(state4618(true, true))}, args...)
			if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("want exit 2, got %v", err)
			}
			if len(captured) != 0 {
				t.Errorf("a usage refusal sent %v", captured)
			}
			if strings.Contains(out+errOut+err.Error(), "sometimes-zz9") {
				t.Errorf("the refusal echoes the word: %v", err)
			}
		})
	}
}

// --dry-run reads, prints what set would do, sends NO mutation, and says it did not check the right to write.
func TestSetRemoteImagesDryRunSendsNoMutation4618(t *testing.T) {
	for word, previous := range map[string]string{"on": state4618(false, false), "off": state4618(true, true), "default": state4618(true, true)} {
		t.Run(word, func(t *testing.T) {
			out, _, captured, err := run4618(t, map[string]string{readOp4618: read4618(previous), writeOp4618: write4618(state4618(true, true))},
				"set", memID4618, word, "--dry-run")
			if err != nil {
				t.Fatal(err)
			}
			if _, sent := captured[writeOp4618]; sent {
				t.Fatalf("--dry-run sent the mutation: %s", captured[writeOp4618])
			}
			if _, read := captured[readOp4618]; !read {
				t.Error("--dry-run must read the current value")
			}
			if !strings.Contains(out, "dry run") || !strings.Contains(out, "not check") || !strings.Contains(out, "right to write") {
				t.Errorf("the output must say it is a dry run and that the right to write was not checked: %q", out)
			}
		})
	}
	// An unchanged target says so.
	out, _, _, err := run4618(t, map[string]string{readOp4618: read4618(state4618(true, true))}, "set", memID4618, "on", "--dry-run")
	if err != nil || !strings.Contains(out, "already on (set)") {
		t.Errorf("dry run, already on: %v %q", err, out)
	}
}

func TestSetRemoteImagesDryRunJSON4618(t *testing.T) {
	out, _, _, err := run4618(t, map[string]string{readOp4618: read4618(state4618(false, false))}, "set", memID4618, "on", "--dry-run", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Memory   string          `json:"memory"`
		Enabled  *bool           `json:"enabled"`
		IsSet    *bool           `json:"isSet"`
		Previous json.RawMessage `json:"previous"`
		Changed  *bool           `json:"changed"`
		DryRun   bool            `json:"dryRun"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if d.Memory != memURN4618 || !d.DryRun || d.Changed == nil || !*d.Changed || d.Enabled == nil || !*d.Enabled || d.IsSet == nil || !*d.IsSet {
		t.Errorf("dto = %+v: %s", d, out)
	}
	if !strings.Contains(strings.Join(strings.Fields(string(d.Previous)), ""), `{"enabled":false,"isSet":false}`) {
		t.Errorf("previous = %s", d.Previous)
	}
}

// The text and --json of a real set, per word. `on` states what it does; nothing changed is said, not a success.
func TestSetRemoteImagesResult4618(t *testing.T) {
	cases := []struct {
		name, word, previous, after string
		want                        []string
	}{
		{"off to on", "on", state4618(false, true), state4618(true, true), []string{"remote images: off (set) -> on (set)", "other sites"}},
		{"default to off", "off", state4618(false, false), state4618(false, true), []string{"remote images: off (class default) -> off (set)"}},
		{"on to default", "default", state4618(true, true), state4618(false, false), []string{"remote images: on (set) -> off (class default)"}},
		{"already on", "on", state4618(true, true), state4618(true, true), []string{"already on (set); nothing changed", "other sites"}},
		{"already default", "default", state4618(false, false), state4618(false, false), []string{"already off (class default); nothing changed"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, _, _, err := run4618(t, map[string]string{readOp4618: read4618(c.previous), writeOp4618: write4618(c.after)}, "set", memID4618, c.word)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range c.want {
				if !strings.Contains(out, w) {
					t.Errorf("output lacks %q: %q", w, out)
				}
			}
			if c.word != "on" && strings.Contains(out, "other sites") {
				t.Errorf("only `on` carries the image warning: %q", out)
			}
		})
	}
}

// --json carries the switch and nothing else: the memory, enabled, isSet, previous, changed, dryRun.
func TestSetRemoteImagesJSONShape4618(t *testing.T) {
	out, _, _, err := run4618(t, map[string]string{readOp4618: read4618(state4618(false, false)), writeOp4618: write4618(state4618(true, true))},
		"set", memID4618, "on", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var d map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	keys := []string{}
	for k := range d {
		keys = append(keys, k)
	}
	for _, k := range []string{"memory", "enabled", "isSet", "previous", "changed", "dryRun"} {
		if _, ok := d[k]; !ok {
			t.Errorf("--json lacks %q: %s", k, out)
		}
	}
	if len(keys) != 6 {
		t.Errorf("--json keys = %v, want exactly the six", keys)
	}
	if string(d["changed"]) != "true" || string(d["dryRun"]) != "false" || string(d["enabled"]) != "true" || string(d["isSet"]) != "true" {
		t.Errorf("values: %s", out)
	}
}

// Refusals are printed as the server sent them, with the exit the code maps to, and are never retried under another
// identity: one mutation call, no second read of another kind.
func TestSetRemoteImagesRefusalsArePrintedAsSent4618(t *testing.T) {
	for name, c := range map[string]struct {
		code, msg string
		exit      int
	}{
		"a worker session, App key or run":  {"FORBIDDEN", "Only a person acting as themselves can change this setting.", exitcode.Forbidden},
		"a memory the caller cannot manage": {"NOT_FOUND", "Memory not found", exitcode.NotFound},
	} {
		t.Run(name, func(t *testing.T) {
			out, errOut, captured, err := run4618(t, map[string]string{readOp4618: read4618(state4618(false, false)), writeOp4618: refusal4618(c.code, c.msg)},
				"set", memID4618, "on")
			if err == nil || exitCodeFor(err) != c.exit {
				t.Fatalf("exit = %d (%v), want %d", exitCodeFor(err), err, c.exit)
			}
			if !strings.Contains(err.Error(), c.msg) && !strings.Contains(errOut, c.msg) {
				t.Errorf("the server's text is not shown: %v / %q", err, errOut)
			}
			if strings.Contains(out, "->") || strings.Contains(out, "remote images:") {
				t.Errorf("a refused write printed a result: %q", out)
			}
			if _, sent := captured[writeOp4618]; !sent {
				t.Error("the mutation was not attempted")
			}
		})
	}
}

// get: on (set), off (class default), and a null the surface cannot read prints unreadable, never off.
func TestGetRemoteImages4618(t *testing.T) {
	for name, c := range map[string]struct{ state, want string }{
		"on, set":            {state4618(true, true), "remote images: on (set)"},
		"off, class default": {state4618(false, false), "remote images: off (class default)"},
		"off, set":           {state4618(false, true), "remote images: off (set)"},
		"unreadable":         {"null", "remote images: unreadable"},
	} {
		t.Run(name, func(t *testing.T) {
			out, _, captured, err := run4618(t, map[string]string{readOp4618: read4618(c.state)}, "get", memID4618)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, c.want) {
				t.Errorf("output = %q, want %q", out, c.want)
			}
			if _, sent := captured[writeOp4618]; sent {
				t.Error("get sent a mutation")
			}
			if c.state == "null" && strings.Contains(out, "off") {
				t.Errorf("an unreadable value must not read as off: %q", out)
			}
		})
	}
}

func TestGetRemoteImagesJSON4618(t *testing.T) {
	out, _, _, err := run4618(t, map[string]string{readOp4618: read4618(state4618(true, false))}, "get", memID4618, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var d map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(d) != 4 || string(d["memory"]) != `"`+memURN4618+`"` || string(d["enabled"]) != "true" || string(d["isSet"]) != "false" || string(d["unreadable"]) != "false" {
		t.Errorf("json = %s", out)
	}
	out, _, _, err = run4618(t, map[string]string{readOp4618: read4618("null")}, "get", memID4618, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	if string(d["enabled"]) != "null" || string(d["isSet"]) != "null" || string(d["unreadable"]) != "true" {
		t.Errorf("unreadable json = %s", out)
	}
}

// A URN is resolved to the id before either operation, as the other memory commands do.
func TestRemoteImagesResolvesAMemoryURN4618(t *testing.T) {
	_, _, captured, err := run4618(t, map[string]string{
		"GetMemory": `{"data":{"memory":{"id":"` + memID4618 + `","urn":"` + memURN4618 + `","name":"KB"}}}`,
		readOp4618:  read4618(state4618(false, false)),
		writeOp4618: write4618(state4618(true, true)),
	}, "set", "hrn:mem:acme.com:kb", "on")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(captured[writeOp4618]), `"ref":"`+memID4618+`"`) {
		t.Errorf("mutation variables = %s", captured[writeOp4618])
	}
}

// The help says what `on` does, who may run it, and that default puts the class default back.
func TestRemoteImagesHelp4618(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"memory", "remote-images", "set", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"other sites", "person acting as themselves", "class default", "--dry-run", "FORBIDDEN"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q:\n%s", want, out.String())
		}
	}
}

// A write answered with a null result (a server breaking its schema) must not panic after the write was sent: the
// outcome is reported without the value in effect (cli#4618, BLIND P2).
func TestSetRemoteImagesNullWriteResult4618(t *testing.T) {
	out, _, captured, err := run4618(t, map[string]string{
		readOp4618:  read4618(state4618(false, false)),
		writeOp4618: `{"data":{"setMemoryAuthoredRemoteImages":null}}`,
	}, "set", memID4618, "on")
	if err != nil {
		t.Fatal(err)
	}
	if _, sent := captured[writeOp4618]; !sent {
		t.Fatal("the write was not sent")
	}
	if !strings.Contains(out, "was not shown") || !strings.Contains(out, "other sites") {
		t.Errorf("output = %q", out)
	}
}

// A refused write is attempted once, and the refusal is not followed by another read or write under any identity.
func TestSetRemoteImagesRefusalIsOneAttempt4618(t *testing.T) {
	calls := map[string]int{}
	gql, _ := captureGraphQLFunc(t, func(op string) string {
		calls[op]++
		if op == writeOp4618 {
			return refusal4618("FORBIDDEN", "Only a person acting as themselves can change this setting.")
		}
		return read4618(state4618(false, false))
	})
	f, _, _ := testFactoryTTY(t, "")
	root := NewRootCmd(f)
	root.SetArgs([]string{"memory", "remote-images", "set", memID4618, "on", "--server", gql.URL})
	if err := root.Execute(); err == nil || exitCodeFor(err) != exitcode.Forbidden {
		t.Fatalf("want exit 8, got %v", err)
	}
	if calls[writeOp4618] != 1 || calls[readOp4618] != 1 {
		t.Errorf("calls = %v, want one read and one write", calls)
	}
}

// A read that finds no memory is exit 4 and nothing is written.
func TestRemoteImagesReadNotFound4618(t *testing.T) {
	for _, args := range [][]string{{"get", memID4618}, {"set", memID4618, "on"}} {
		_, _, captured, err := run4618(t, map[string]string{readOp4618: `{"data":{"memory":null}}`, writeOp4618: write4618(state4618(true, true))}, args...)
		if err == nil || exitCodeFor(err) != exitcode.NotFound {
			t.Errorf("%v: want exit 4, got %v", args, err)
		}
		if _, sent := captured[writeOp4618]; sent {
			t.Errorf("%v: a memory that was not found was written", args)
		}
	}
}

// The dry run of `on` carries the same note as the write.
func TestSetRemoteImagesDryRunOnCarriesTheNote4618(t *testing.T) {
	out, _, _, err := run4618(t, map[string]string{readOp4618: read4618(state4618(false, false))}, "set", memID4618, "on", "--dry-run")
	if err != nil || !strings.Contains(out, "other sites") {
		t.Errorf("%v: %q", err, out)
	}
	out, _, _, _ = run4618(t, map[string]string{readOp4618: read4618(state4618(false, false))}, "set", memID4618, "off", "--dry-run")
	if strings.Contains(out, "other sites") {
		t.Errorf("the note belongs to on alone: %q", out)
	}
}
