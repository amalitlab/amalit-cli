package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4230: the combined and failure paths of `app update
// --team-dark-window-seconds`, over cli#4221.

const (
	limitsStored4230 = `{"data":{"app":{"id":"capp1","chatTurnLimits":{"requestMs":900}},"chatTurnLimitMaximums":{"requestMs":300000}}}`
	limitsSet4230    = `{"data":{"updateApp":{"id":"capp1","urn":"hrn:app:acme.com:support","name":"FromLimits","sessionTimeoutSeconds":1,"chatTurnLimits":{"requestMs":42}}}}`
	refused4230      = `{"errors":[{"message":"no","extensions":{"code":"BAD_USER_INPUT"}}]}`
)

func combined4230(extra map[string]string) map[string]string {
	r := map[string]string{"GetAppChatTurnLimits": limitsStored4230, "SetAppChatTurnLimits": limitsSet4230}
	for k, v := range extra {
		r[k] = v
	}
	return r
}

// Both earlier writes are named. Kills: dropping either `written` append.
func TestAppUpdateNotesLimitsAndWindowTogether4230(t *testing.T) {
	_, _, errOut, err := runDarkWindow3912(t, combined4230(map[string]string{"SetAppTeamDarkWindow": darkWindowOK3912, "UpdateApp": refused4230}),
		"--chat-limit", "requestMs=42", "--team-dark-window-seconds", "900", "--name", "Desk", "--yes")
	if err == nil || !strings.Contains(errOut, "note: the chat turn limits and the dark-team window were already written before this failure") {
		t.Fatalf("err %v stderr %q", err, errOut)
	}
}

// Limits written, then the window refused: "were", and nothing after is sent.
// Kills: a verb chosen by len(written) alone, and going on after the refusal.
func TestAppUpdateLimitsThenWindowFailure4230(t *testing.T) {
	captured, _, errOut, err := runDarkWindow3912(t, combined4230(map[string]string{"SetAppTeamDarkWindow": refused4230, "UpdateApp": appUpdateOK1058}),
		"--chat-limit", "requestMs=42", "--team-dark-window-seconds", "900", "--name", "Desk", "--yes")
	if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(errOut, "note: the chat turn limits were already written") {
		t.Fatalf("err %v stderr %q", err, errOut)
	}
	if _, sent := captured["UpdateApp"]; sent {
		t.Error("the other settings were sent after the window was refused")
	}
}

// The window with another setting: both sent, the receipt from the later write.
// Kills: taking the receipt from the window reply when other settings were written.
func TestAppUpdateWindowWithOtherSettings4230(t *testing.T) {
	later := strings.Replace(appUpdateOK1058, `"name":"Support"`, `"name":"FromUpdate"`, 1)
	captured, out, errOut, err := runDarkWindow3912(t, map[string]string{"SetAppTeamDarkWindow": darkWindowOK3912, "UpdateApp": later},
		"--team-dark-window-seconds", "900", "--name", "Desk", "--yes", "--json")
	if err != nil {
		t.Fatalf("%v %s", err, errOut)
	}
	if len(captured) != 2 || !strings.Contains(out, `"name": "FromUpdate"`) || !strings.Contains(out, "teamDarkWindowSeconds") {
		t.Fatalf("requests %v out %s", captured, out)
	}
}

// The window with chat limits only: no third write, the receipt from the window reply.
// Kills: counting the window among the other changes.
func TestAppUpdateWindowWithChatLimitsOnly4230(t *testing.T) {
	captured, out, errOut, err := runDarkWindow3912(t, combined4230(map[string]string{"SetAppTeamDarkWindow": darkWindowOK3912}),
		"--chat-limit", "requestMs=42", "--team-dark-window-seconds", "900", "--yes", "--json")
	if err != nil {
		t.Fatalf("%v %s", err, errOut)
	}
	if _, sent := captured["UpdateApp"]; sent || !strings.Contains(out, `"name": "Support"`) {
		t.Fatalf("requests %v out %s", captured, out)
	}
}

// updateApp: null on the window write is an unknown outcome, and nothing follows.
// Kills: reading a null App as success.
func TestAppUpdateWindowNullReplyIsUnknown4230(t *testing.T) {
	captured, out, _, err := runDarkWindow3912(t, map[string]string{"SetAppTeamDarkWindow": `{"data":{"updateApp":null}}`, "UpdateApp": appUpdateOK1058},
		"--team-dark-window-seconds", "900", "--name", "Desk", "--yes")
	if err == nil || exitCodeFor(err) != exitcode.Unavailable || !strings.Contains(err.Error(), "outcome unknown") {
		t.Fatalf("err %v", err)
	}
	if _, sent := captured["UpdateApp"]; sent || strings.Contains(out, "Updated") {
		t.Errorf("requests %v out %q", captured, out)
	}
}

// A connection dropped on the window write is an unknown outcome, sent once.
// Kills: returning the mapped error without the unknown-outcome wording, and a retry.
func TestAppUpdateWindowTransportFailureIsUnknown4230(t *testing.T) {
	var mu sync.Mutex
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		var req struct{ OperationName string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		mu.Lock()
		sent = append(sent, req.OperationName)
		mu.Unlock()
		// The request arrived; the connection closes with no answer.
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(srv.Close)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"app", "update", appRef1058, "--team-dark-window-seconds", "900", "--name", "Desk", "--yes", "--server", srv.URL})
	err := root.Execute()
	srv.Close()
	if err == nil || exitCodeFor(err) != exitcode.Unavailable || !strings.Contains(err.Error(), "outcome unknown") {
		t.Fatalf("exit %d err %v", exitCodeFor(err), err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(sent, ","); got != "SetAppTeamDarkWindow" {
		t.Errorf("sent %q", got)
	}
}

// A gateway's 5xx on the window write, with no GraphQL body, is an unknown
// outcome too: sent once, and nothing follows (cli#4283).
// Kills: reading a bodiless 5xx as a refusal, and a retry.
func TestAppUpdateWindowGatewayErrorIsUnknown4283(t *testing.T) {
	var mu sync.Mutex
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		var req struct{ OperationName string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		mu.Lock()
		sent = append(sent, req.OperationName)
		mu.Unlock()
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("<html>Bad Gateway</html>"))
	}))
	t.Cleanup(srv.Close)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"app", "update", appRef1058, "--team-dark-window-seconds", "900", "--name", "Desk", "--yes", "--server", srv.URL})
	err := root.Execute()
	// Close waits for outstanding requests, so what was sent is complete.
	srv.Close()
	if err == nil || exitCodeFor(err) != exitcode.Unavailable || !strings.Contains(err.Error(), "outcome unknown") || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("exit %d err %v", exitCodeFor(err), err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(sent, ","); got != "SetAppTeamDarkWindow" || strings.Contains(out.String(), "Updated") {
		t.Errorf("sent %q, stdout %q", got, out.String())
	}
}

// One sentence about an older server, the same in the help and in the usage text
// (cli#4249). 0.92.0 is the first server version bump after the argument merged.
const darkWindowOlderServer4249 = "Needs a server at 0.92.0 or later; a server without the setting rejects that request " +
	"before it runs (exit 2, the CLI and server schema versions are out of sync), so the window and the other settings " +
	"are not written; chat limits, which go first, stay written and the command says so."

func help4249(t *testing.T, args ...string) string {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetOut(out)
	root.SetArgs(append(args, "--help"))
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

// usageEntry4249 is the one line of agentic-usage.md that documents a command,
// with backticks dropped so its prose compares with the help.
func usageEntry4249(t *testing.T, prefix string) string {
	t.Helper()
	doc, err := os.ReadFile("agentic/agentic-usage.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.ReplaceAll(line, "`", "")
		}
	}
	t.Fatalf("agentic-usage.md has no line starting %q", prefix)
	return ""
}

// The range and default come from one source in the `app update` help, its flag
// usage, the `team dark` help and both usage entries, and the older-server
// sentence is the same in help and usage.
func TestAppUpdateDarkWindowHelp4230(t *testing.T) {
	help := help4249(t, "app", "update")
	usage := usageEntry4249(t, "amalit app update <app-ref>")
	for name, c := range map[string]struct{ text, want string }{
		"long help":   {help, cmdutil.DarkWindowRangeHelp + " seconds, " + cmdutil.DarkWindowDefaultHelp + " by default"},
		"flag usage":  {help, "before it is dark: " + cmdutil.DarkWindowRangeHelp + ", default " + cmdutil.DarkWindowDefaultHelp},
		"usage":       {usage, cmdutil.DarkWindowRangeHelp + ", default " + cmdutil.DarkWindowDefaultHelp},
		"dark help":   {help4249(t, "team", "dark"), "(" + cmdutil.DarkWindowDefaultHelp + " unless"},
		"dark usage":  {usageEntry4249(t, "amalit team dark "), "default " + cmdutil.DarkWindowDefaultHelp + ")"},
		"help older":  {help, darkWindowOlderServer4249},
		"usage older": {usage, darkWindowOlderServer4249},
	} {
		if !strings.Contains(c.text, c.want) {
			t.Errorf("%s lacks %q", name, c.want)
		}
	}
	// "that request" is read after the request it names.
	if named, older := strings.Index(usage, "SetAppTeamDarkWindow request"), strings.Index(usage, "rejects that request"); named < 0 || older < named {
		t.Errorf("the usage text says \"that request\" before naming it (named at %d, referred to at %d)", named, older)
	}
}

// olderServer4249 validates each operation against the schema snapshot with
// updateApp's teamDarkWindowSeconds taken out, as a server without the setting
// would, and records the operations it was sent. The refusal is answered with
// refusalStatus: a server may send 200 or 400.
func olderServer4249(t *testing.T, refusalStatus int, responses map[string]string) (*httptest.Server, *[]string) {
	t.Helper()
	sdl, err := os.ReadFile("../../schema/schema.graphql")
	if err != nil {
		t.Fatal(err)
	}
	schema, err := gqlparser.LoadSchema(&ast.Source{Name: "schema.graphql", Input: string(sdl)})
	if err != nil {
		t.Fatal(err)
	}
	field := schema.Mutation.Fields.ForName("updateApp")
	var args ast.ArgumentDefinitionList
	for _, a := range field.Arguments {
		if a.Name != "teamDarkWindowSeconds" {
			args = append(args, a)
		}
	}
	if len(args) == len(field.Arguments) {
		t.Fatal("the snapshot's updateApp has no teamDarkWindowSeconds to remove")
	}
	field.Arguments = args
	sent := &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		var req struct{ OperationName, Query string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		*sent = append(*sent, req.OperationName)
		w.Header().Set("Content-Type", "application/json")
		doc, perr := parser.ParseQuery(&ast.Source{Name: req.OperationName, Input: req.Query})
		if perr != nil {
			t.Error(perr)
			return
		}
		if errs := validator.Validate(schema, doc); len(errs) > 0 {
			w.WriteHeader(refusalStatus)
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{
				"message":    errs[0].Message,
				"extensions": map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"},
			}}})
			return
		}
		_, _ = w.Write([]byte(responses[req.OperationName]))
	}))
	t.Cleanup(srv.Close)
	return srv, sent
}

// What the help promises of an older server: the chat limits are written, the
// window is refused, and the other settings are never sent.
func TestAppUpdateWindowOnAnOlderServer4249(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusBadRequest} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv, sent := olderServer4249(t, status, combined4230(map[string]string{"UpdateApp": appUpdateOK1058}))
			f, out := testFactory(t)
			errOut := &strings.Builder{}
			f.IOStreams.ErrOut = errOut
			root := NewRootCmd(f)
			root.SetArgs([]string{"app", "update", appRef1058, "--chat-limit", "requestMs=42", "--team-dark-window-seconds", "900", "--name", "Desk", "--yes", "--server", srv.URL})
			err := root.Execute()
			if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "out of sync") || !strings.Contains(err.Error(), "teamDarkWindowSeconds") {
				t.Fatalf("err %v", err)
			}
			if got, want := strings.Join(*sent, ","), "GetAppChatTurnLimits,SetAppChatTurnLimits,SetAppTeamDarkWindow"; got != want {
				t.Errorf("sent %s, want %s", got, want)
			}
			if !strings.Contains(errOut.String(), "note: the chat turn limits were already written") || strings.Contains(out.String(), "Updated") {
				t.Errorf("stderr %q stdout %q", errOut.String(), out.String())
			}
		})
	}
}
