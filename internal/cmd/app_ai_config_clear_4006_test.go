package cmd

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#4006 (hadron-server#1734, cor:dmo:050:12): `app ai-config clear` is one
// clearAppAIConfig mutation with the ref as typed. No App, key or config is
// read, so the command works for a platform admin who may not read the App.

const appAIConfigCleared4006 = `{"data":{"clearAppAIConfig":true}}`

func runAppAIConfig4006(t *testing.T, response string, args ...string) (ops []string, vars map[string]any, stdout string, err error) {
	t.Helper()
	gql, captured := captureGraphQLFunc(t, func(op string) string {
		ops = append(ops, op)
		return response
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"app", "ai-config"}, args...), "--server", gql.URL))
	err = root.Execute()
	if raw, ok := captured["ClearAppAIConfig"]; ok {
		if e := json.Unmarshal(raw, &vars); e != nil {
			t.Fatal(e)
		}
	}
	return ops, vars, out.String(), err
}

func TestAppAIConfigClearSendsOneMutationWithTheRefAsTyped4006(t *testing.T) {
	for _, ref := range []string{"hrn:app:acme.com:support", " acme.com:support ", "01a0e93ca2447c9a87ddcea9583e8c25"} {
		ops, vars, out, err := runAppAIConfig4006(t, appAIConfigCleared4006, "clear", ref, "--yes")
		if err != nil {
			t.Fatalf("%q: %v", ref, err)
		}
		if len(ops) != 1 || ops[0] != "ClearAppAIConfig" {
			t.Fatalf("%q: want exactly one ClearAppAIConfig, got %v", ref, ops)
		}
		if len(vars) != 1 || vars["appRef"] != ref {
			t.Errorf("variables = %#v, want only appRef %q", vars, ref)
		}
		if want := "✓ cleared the AI configuration of " + ref + "\n"; out != want {
			t.Errorf("stdout = %q, want %q", out, want)
		}
	}
}

func TestAppAIConfigClearRefusesWithoutARequest4006(t *testing.T) {
	for name, args := range map[string][]string{
		"no --yes off a terminal": {"clear", "hrn:app:acme.com:support"},
		"blank ref":               {"clear", "  ", "--yes"},
	} {
		ops, _, out, err := runAppAIConfig4006(t, appAIConfigCleared4006, args...)
		if err == nil || exitCodeFor(err) != exitcode.Usage || len(ops) != 0 || out != "" {
			t.Errorf("%s: err=%v ops=%v out=%q", name, err, ops, out)
		}
	}
}

func TestAppAIConfigClearAsksOnATerminal4006(t *testing.T) {
	for answer, wantCalls := range map[string]int{"y\n": 1, "n\n": 0} {
		calls := 0
		gql := captureGraphQLFuncOnly4006(t, &calls)
		f, _, errOut := testFactoryTTY(t, answer)
		root := NewRootCmd(f)
		root.SetArgs([]string{"app", "ai-config", "clear", "hrn:app:acme.com:support", "--server", gql})
		err := root.Execute()
		if calls != wantCalls {
			t.Errorf("answer %q: %d calls, want %d (err %v)", answer, calls, wantCalls, err)
		}
		// cli#4032: yes succeeds; no is the "cancelled" exit.
		if answer == "y\n" && err != nil {
			t.Errorf("answer %q: %v", answer, err)
		}
		if answer == "n\n" && (err == nil || exitCodeFor(err) != exitcode.Cancelled) {
			t.Errorf("answer %q: err = %v, want exit %d", answer, err, exitcode.Cancelled)
		}
		if !strings.Contains(errOut.String(), "AI configuration of App hrn:app:acme.com:support") {
			t.Errorf("answer %q: the prompt must name what is cleared: %q", answer, errOut.String())
		}
	}
}

func captureGraphQLFuncOnly4006(t *testing.T, calls *int) string {
	t.Helper()
	gql, _ := captureGraphQLFunc(t, func(string) string {
		*calls++
		return appAIConfigCleared4006
	})
	return gql.URL
}

// --json carries the server's boolean; an answer of false is not a success.
func TestAppAIConfigClearJSON4006(t *testing.T) {
	_, _, out, err := runAppAIConfig4006(t, appAIConfigCleared4006, "clear", "hrn:app:acme.com:support", "--yes", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if e := json.Unmarshal([]byte(out), &got); e != nil {
		t.Fatalf("%v: %q", e, out)
	}
	if len(got) != 2 || got["app"] != "hrn:app:acme.com:support" || got["cleared"] != true {
		t.Errorf("json = %#v", got)
	}
	_, _, out, err = runAppAIConfig4006(t, `{"data":{"clearAppAIConfig":false}}`, "clear", "hrn:app:acme.com:support", "--yes")
	if err == nil || exitCodeFor(err) != exitcode.Error || strings.Contains(out, "cleared") {
		t.Errorf("a false answer: err=%v out=%q", err, out)
	}
}

// cli#4032: a false answer with --json writes the payload, then fails. The error
// envelope is renderError's, so the test goes through it: stdout stays one
// document and the envelope goes to stderr.
func TestAppAIConfigClearFalseJSONIsOneDocument4032(t *testing.T) {
	gql, _ := captureGraphQLFunc(t, func(string) string { return `{"data":{"clearAppAIConfig":false}}` })
	f, out := testFactory(t)
	errOut := &strings.Builder{}
	f.IOStreams.ErrOut = errOut
	root := NewRootCmd(f)
	root.SetArgs([]string{"app", "ai-config", "clear", "hrn:app:acme.com:support", "--yes", "--json", "--server", gql.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("a false answer must fail")
	}
	if code := renderError(f, err); code != exitcode.Error {
		t.Errorf("exit %d, want %d", code, exitcode.Error)
	}
	var doc map[string]any
	if e := json.Unmarshal([]byte(out.String()), &doc); e != nil {
		t.Fatalf("stdout is not one JSON document: %v: %q", e, out.String())
	}
	if len(doc) != 2 || doc["app"] != "hrn:app:acme.com:support" || doc["cleared"] != false {
		t.Errorf("stdout = %#v", doc)
	}
	var envelope struct {
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if e := json.Unmarshal([]byte(errOut.String()), &envelope); e != nil || envelope.Error.Code != exitcode.Error {
		t.Errorf("stderr is not the error envelope: %v: %q", e, errOut.String())
	}
}

func TestAppAIConfigClearRefusalsKeepExitAndServerCode4006(t *testing.T) {
	for code, want := range map[string]int{
		"APP_NOT_FOUND":   exitcode.NotFound,
		"FORBIDDEN":       exitcode.Forbidden,
		"APP_DELETED":     exitcode.Conflict,
		"APP_UNINSTALLED": exitcode.Conflict,
		// cli#4032: an ambiguous legacy URN. Its code is not an _AMBIGUOUS one, so it is exit 1 today.
		"AmbiguousLegacyUrnError": exitcode.Error,
	} {
		ops, _, out, err := runAppAIConfig4006(t, `{"errors":[{"message":"refused: `+code+`","extensions":{"code":"`+code+`"}}]}`,
			"clear", "hrn:app:acme.com:support", "--yes")
		if err == nil || exitCodeFor(err) != want || len(ops) != 1 || out != "" {
			t.Errorf("%s: err=%v ops=%v out=%q", code, err, ops, out)
			continue
		}
		var coded interface{ ServerCode() string }
		if !errors.As(err, &coded) || coded.ServerCode() != code {
			t.Errorf("%s: err=%v must carry serverCode", code, err)
		}
	}
}

func TestAppAIConfigClearHelp4006(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetOut(out)
	root.SetArgs([]string{"app", "ai-config", "clear", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"every named configuration",
		`only the one named "default"`,
		"chatbot AI config selection",
		`not "hadron app chatbot-ai-config clear"`,
		"--yes",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help is missing %q:\n%s", want, help)
		}
	}
}
