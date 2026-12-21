package cmd

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// cli#3927 (companion of hadron-server#378, cor:dmo:060:03): `edge add` shows the
// createEdge warning edge.create.reverse-exists, with the existing link's URN in
// the warning's own `edgeUrn` field. Text mode prints it on stderr after the
// unchanged receipt; --json carries an always-present `warnings` array. Exit code
// and the rest of the output do not change.

const (
	reverseCode3927 = "edge.create.reverse-exists"
	reverseText3927 = "An edge with the same name already points the other way."
	reverseURN3927  = "hrn:edge:acme.com:kb:start-here:contrasts-with:findings:flaky-ci"
)

func reverseWarning3927(path string) string {
	return `{"path":"` + path + `","code":"` + reverseCode3927 + `","text":` + quote1142(reverseText3927) + `,"edgeUrn":"` + reverseURN3927 + `"}`
}

// runEdgeAdd3927 runs `edge add` against a server answering createEdge with body
// (which may carry extensions) and returns stdout, stderr and the error.
func runEdgeAdd3927(t *testing.T, createEdgeBody string, extra ...string) (string, string, error) {
	t.Helper()
	s := newOpServer(t, func(op string) (int, string) {
		switch op {
		case "ResolveUrn":
			return 200, `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`
		case "CreateEdgeMarked", "CreateEdge":
			return 200, createEdgeBody
		}
		return 0, ""
	})
	f, out := testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	args := append([]string{"edge", "add", "--from", "a.com::m::x", "--to", "a.com::m::y", "--name", "contrasts-with", "--server", s.url}, extra...)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), errOut.String(), err
}

func okEdge3927(extensions string) string {
	body := `{"data":{"createEdge":` + edgeWithSeq("3") + `}`
	if extensions != "" {
		body += `,"extensions":` + extensions
	}
	return body + `}`
}

func TestEdgeAddPrintsTheReverseLinkWarning3927(t *testing.T) {
	plainOut, plainErr, err := runEdgeAdd3927(t, okEdge3927(""))
	if err != nil || plainErr != "" {
		t.Fatalf("baseline: err=%v stderr=%q", err, plainErr)
	}
	out, stderr, err := runEdgeAdd3927(t, okEdge3927(`{"warnings":[`+reverseWarning3927("createEdge")+`]}`))
	if err != nil {
		t.Fatalf("a warned create must still exit 0: %v", err)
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
}

func TestEdgeAddJSONCarriesTheWarning3927(t *testing.T) {
	warned := okEdge3927(`{"warnings":[` + reverseWarning3927("createEdge") + `]}`)
	_, textErr, err := runEdgeAdd3927(t, warned)
	if err != nil {
		t.Fatal(err)
	}
	out, stderr, err := runEdgeAdd3927(t, warned, "--json")
	if err != nil {
		t.Fatal(err)
	}
	// cli#3927 (follow-up): the same stderr line as text mode, as nodewarnings.go does; the document is unchanged.
	want := "warning: [" + reverseCode3927 + "] " + reverseText3927 + " (existing link: " + reverseURN3927 + ")\n"
	if stderr != want {
		t.Errorf("--json stderr = %q, want %q", stderr, want)
	}
	if stderr != textErr {
		t.Errorf("--json stderr = %q, want the text-mode line %q", stderr, textErr)
	}
	var dto struct {
		ID       string `json:"id"`
		Warnings []struct {
			Code    string  `json:"code"`
			Text    string  `json:"text"`
			EdgeURN *string `json:"edgeUrn"`
		} `json:"warnings"`
		Seq *int `json:"sourceEdgeSetSeq"`
	}
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if dto.ID != "e1" || dto.Seq == nil || *dto.Seq != 3 {
		t.Errorf("the edge itself must not change: %s", out)
	}
	if len(dto.Warnings) != 1 || dto.Warnings[0].Code != reverseCode3927 || dto.Warnings[0].Text != reverseText3927 || dto.Warnings[0].EdgeURN == nil || *dto.Warnings[0].EdgeURN != reverseURN3927 {
		t.Errorf("warnings = %+v", dto.Warnings)
	}
}

// Acceptance 4: no warning from the server (an older one, or none to give) leaves
// an empty array, never null, and nothing on stderr.
func TestEdgeAddWithoutAWarningHasAnEmptyArray3927(t *testing.T) {
	for name, body := range map[string]string{
		"no extensions": okEdge3927(""),
		"empty list":    okEdge3927(`{"warnings":[]}`),
		"other root":    okEdge3927(`{"warnings":[` + reverseWarning3927("updateEdge") + `]}`),
		"malformed":     okEdge3927(`{"warnings":[null,{"path":"createEdge","code":7,"text":"bad"}]}`),
		"not a list":    okEdge3927(`{"warnings":"nope"}`),
	} {
		t.Run(name, func(t *testing.T) {
			out, stderr, err := runEdgeAdd3927(t, body, "--json")
			if err != nil {
				t.Fatal(err)
			}
			var dto map[string]json.RawMessage
			if json.Unmarshal([]byte(out), &dto) != nil {
				t.Fatalf("not JSON: %s", out)
			}
			w, present := dto["warnings"]
			if !present || string(w) == "null" {
				t.Fatalf("warnings must be present and never null: %s", out)
			}
			if string(w) != "[]" {
				t.Errorf("warnings = %s, want []", w)
			}
			if strings.Contains(stderr, "warning:") {
				t.Errorf("stderr = %q", stderr)
			}
		})
	}
}

// An unknown code with no edgeUrn is passed through: URN null under --json, and no link on the stderr line.
func TestEdgeAddWarningWithoutALink3927(t *testing.T) {
	body := okEdge3927(`{"warnings":[{"path":"createEdge","code":"future.code","text":"Future advice"}]}`)
	out, _, err := runEdgeAdd3927(t, body, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var dto struct {
		Warnings []map[string]any `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &dto); err != nil || len(dto.Warnings) != 1 || dto.Warnings[0]["code"] != "future.code" {
		t.Fatalf("unknown code must pass through: %s", out)
	}
	if v, has := dto.Warnings[0]["edgeUrn"]; !has || v != nil {
		t.Errorf("edgeUrn must be present and null: %s", out)
	}
	_, stderr, err := runEdgeAdd3927(t, body)
	if err != nil {
		t.Fatal(err)
	}
	if stderr != "warning: [future.code] Future advice\n" {
		t.Errorf("stderr = %q", stderr)
	}
}

// An empty or whitespace-only edgeUrn names no link: the line must not offer one, and
// --json says null, as it does when the server named none (cli#4246 F10, cli#4309).
// The warning itself is still shown, and a real URN stays in its own field.
func TestEdgeAddWarningWithAnEmptyLink3927(t *testing.T) {
	for name, urn := range map[string]string{"empty": ``, "spaces": `   `, "tab and newline": `\t\n `} {
		t.Run(name, func(t *testing.T) {
			body := okEdge3927(`{"warnings":[{"path":"createEdge","code":"future.code","text":"Future advice","edgeUrn":"` + urn + `"}]}`)
			_, stderr, err := runEdgeAdd3927(t, body)
			if err != nil {
				t.Fatal(err)
			}
			if stderr != "warning: [future.code] Future advice\n" {
				t.Errorf("stderr = %q", stderr)
			}
			out, _, err := runEdgeAdd3927(t, body, "--json")
			if err != nil {
				t.Fatal(err)
			}
			var dto struct {
				Warnings []map[string]any `json:"warnings"`
			}
			if err := json.Unmarshal([]byte(out), &dto); err != nil || len(dto.Warnings) != 1 {
				t.Fatalf("not the expected JSON: %s", out)
			}
			if v, has := dto.Warnings[0]["edgeUrn"]; !has || v != nil {
				t.Errorf("a blank edgeUrn must read null under --json: %s", out)
			}
		})
	}
}

func TestEdgeAddSeveralWarningsAndAHostileCode3927(t *testing.T) {
	_, stderr, err := runEdgeAdd3927(t, okEdge3927(`{"warnings":[{"path":"createEdge","code":"first\u001b[31m\nforged","text":"One"},{"path":"createEdge","code":"second.code","text":"Two"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	if len(lines) != 2 || strings.ContainsRune(stderr, 0x1b) || !strings.HasSuffix(lines[0], "One") || lines[1] != "warning: [second.code] Two" {
		t.Errorf("stderr = %q", stderr)
	}
}

type brokenWriter3927 struct{}

func (brokenWriter3927) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// The edge is already created when the receipt is written: a failed write must not take the advice with it.
func TestEdgeAddKeepsTheWarningWhenTheReceiptFails3927(t *testing.T) {
	for _, c := range []struct {
		name string
		mode []string
	}{{"text", nil}, {"json", []string{"--json"}}} {
		t.Run(c.name, func(t *testing.T) {
			s := newOpServer(t, func(op string) (int, string) {
				switch op {
				case "ResolveUrn":
					return 200, `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`
				case "CreateEdgeMarked":
					return 200, okEdge3927(`{"warnings":[` + reverseWarning3927("createEdge") + `]}`)
				}
				return 0, ""
			})
			f, _ := testFactory(t)
			errOut := &strings.Builder{}
			f.IOStreams.Out, f.IOStreams.ErrOut = brokenWriter3927{}, errOut
			root := NewRootCmd(f)
			root.SetArgs(append([]string{"edge", "add", "--from", "a.com::m::x", "--to", "a.com::m::y", "--name", "contrasts-with", "--server", s.url}, c.mode...))
			if err := root.Execute(); err == nil {
				t.Errorf("%v: a failed receipt write must still fail", c.mode)
			}
			if !strings.Contains(errOut.String(), "warning: ["+reverseCode3927+"]") {
				t.Errorf("%v: stderr = %q", c.mode, errOut.String())
			}
		})
	}
}

// Acceptance 3: a refused create shows no warning, even when the failing response
// carries extensions.
func TestEdgeAddRefusedCreateShowsNoWarning3927(t *testing.T) {
	for name, body := range map[string]string{
		"EDGE_LOC_CONFLICT": `{"errors":[{"message":"an edge with this loc exists","extensions":{"code":"EDGE_LOC_CONFLICT"}}],"data":null,"extensions":{"warnings":[` + reverseWarning3927("createEdge") + `]}}`,
		"target not found":  `{"errors":[{"message":"target not found","extensions":{"code":"NOT_FOUND"}}],"data":{"createEdge":null},"extensions":{"warnings":[` + reverseWarning3927("createEdge") + `]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, stderr, err := runEdgeAdd3927(t, body)
			if err == nil {
				t.Fatal("a refused create must fail")
			}
			if strings.Contains(stderr, "warning:") || strings.Contains(stderr, reverseURN3927) {
				t.Errorf("no warning on a refusal: %q", stderr)
			}
		})
	}
}

// The older-server path (the marker field refused, then the plain operation)
// still shows the warning once.
func TestEdgeAddWarnsOnTheMarkerFallback3927(t *testing.T) {
	s := newOpServer(t, func(op string) (int, string) {
		switch op {
		case "ResolveUrn":
			return 200, `{"data":{"resolveUrn":{"id":"n1","kind":"node","memoryId":"mem1"}}}`
		case "CreateEdgeMarked":
			return 200, skewJSON("sourceEdgeSetSeq", "Edge")
		case "CreateEdge":
			return 200, okEdge3927(`{"warnings":[` + reverseWarning3927("createEdge") + `]}`)
		}
		return 0, ""
	})
	f, _ := testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs([]string{"edge", "add", "--from", "a.com::m::x", "--to", "a.com::m::y", "--name", "contrasts-with", "--server", s.url})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Count(errOut.String(), "warning: ["+reverseCode3927+"]") != 1 || !strings.Contains(errOut.String(), reverseURN3927) {
		t.Errorf("stderr = %q", errOut.String())
	}
}

// A server-supplied code, text or URN is data: control characters never reach the
// terminal.
func TestEdgeAddWarningIsSanitised3927(t *testing.T) {
	hostile := `{"path":"createEdge","code":"edge.create.reverse-exists","text":"bad\u001b[31mtext\nforged: line","edgeUrn":"hrn:edge:x\u001b]0;pwned\u0007"}`
	_, stderr, err := runEdgeAdd3927(t, okEdge3927(`{"warnings":[`+hostile+`]}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(stderr, 0x1b) || strings.ContainsRune(stderr, 0x07) || strings.Count(stderr, "\n") != 1 {
		t.Errorf("control characters or a forged line reached stderr: %q", stderr)
	}
}
