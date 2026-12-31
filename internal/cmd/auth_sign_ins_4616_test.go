package cmd

// cli#4616: `amalit auth sign-ins`, the caller's own connected providers over Query.mySignIns (amalit-server#9061).
// The security conditions: the document selects exactly the DTO's fields, nothing outside the DTO prints (text or
// --json), server text is printed terminal-safe, and a refused principal is told whose sign-in it needs.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

func signInsServer4616(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OperationName string `json:"operationName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.OperationName != "MySignIns" {
			t.Errorf("unexpected operation %q", req.OperationName)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runSignIns4616(t *testing.T, url string, jsonOut bool) (out, errOut string, code int) {
	t.Helper()
	f, o := testFactory(t)
	e := &strings.Builder{}
	f.IOStreams.ErrOut = e
	args := []string{"auth", "sign-ins", "--server", url}
	if jsonOut {
		args = append(args, "--json")
	}
	root := NewRootCmd(f)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		code = renderError(f, err)
	}
	return o.String(), e.String(), code
}

const signInsBody4616 = `{"data":{"mySignIns":{
  "signIns":[
    {"provider":"GOOGLE","addedAt":"2026-11-02T10:00:00Z","canDisconnect":true,"disconnectBlockedReason":null,"email":"leak@example.test","ipAddress":"203.0.113.9","userAgent":"Mozilla/5.0","location":"Oslo"},
    {"provider":"APPLE","addedAt":null,"canDisconnect":false,"disconnectBlockedReason":"It is your only way to sign in.","deviceId":"dev-77"}],
  "connectable":["GITHUB"],"hasEmail":false,"email":"leak@example.test","history":[{"at":"x","ip":"203.0.113.9"}]}}}`

// The document selects exactly the DTO's fields, and nothing else: no email, address, device or history.
func TestSignInsDocumentSelectsExactlyTheDTOFields4616(t *testing.T) {
	doc, err := parser.ParseQuery(&ast.Source{Input: gen.MySignIns_Operation})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	var walk func(prefix string, set ast.SelectionSet)
	walk = func(prefix string, set ast.SelectionSet) {
		for _, s := range set {
			f, ok := s.(*ast.Field)
			if !ok {
				t.Fatalf("a fragment or spread in the document: %T", s)
			}
			p := prefix + f.Name
			if len(f.SelectionSet) == 0 {
				paths = append(paths, p)
			} else {
				walk(p+".", f.SelectionSet)
			}
		}
	}
	walk("", doc.Operations[0].SelectionSet)
	sort.Strings(paths)
	want := []string{"mySignIns.connectable", "mySignIns.hasEmail", "mySignIns.signIns.addedAt", "mySignIns.signIns.canDisconnect", "mySignIns.signIns.disconnectBlockedReason", "mySignIns.signIns.provider"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("selected %v, want %v", paths, want)
	}
}

// A response with extra, unlisted fields (at the top and inside a sign-in) shows none of them in text or --json.
func TestSignInsPrintsNothingOutsideTheDTO4616(t *testing.T) {
	srv := signInsServer4616(t, 200, signInsBody4616)
	for _, js := range []bool{false, true} {
		out, errOut, code := runSignIns4616(t, srv.URL, js)
		if code != 0 {
			t.Fatalf("json=%v exit %d: %s", js, code, errOut)
		}
		for _, leak := range []string{"leak@example.test", "203.0.113.9", "Mozilla", "Oslo", "dev-77", "history"} {
			if strings.Contains(out+errOut, leak) {
				t.Errorf("json=%v: %q reached the output:\n%s", js, leak, out)
			}
		}
	}
}

// Golden: the --json shape, key for key.
func TestSignInsJSONShape4616(t *testing.T) {
	srv := signInsServer4616(t, 200, signInsBody4616)
	out, _, code := runSignIns4616(t, srv.URL, true)
	if code != 0 {
		t.Fatal(out)
	}
	var got, want any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := json.Unmarshal([]byte(`{"signIns":[
		{"provider":"google","addedAt":"2026-11-02T10:00:00Z","canDisconnect":true,"disconnectBlockedReason":null},
		{"provider":"apple","addedAt":null,"canDisconnect":false,"disconnectBlockedReason":"It is your only way to sign in."}],
		"connectable":["github"],"hasEmail":false}`), &want); err != nil {
		t.Fatal(err)
	}
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Fatalf("shape:\n got %s\nwant %s", g, w)
	}
}

func TestSignInsTextShowsRowsReasonAndTheRest4616(t *testing.T) {
	srv := signInsServer4616(t, 200, signInsBody4616)
	out, _, _ := runSignIns4616(t, srv.URL, false)
	for _, want := range []string{"PROVIDER", "google", "2026-11-02T10:00:00Z", "apple", "-", "apple cannot be removed: It is your only way to sign in.", "Email sign-in: no", "Can still connect: github"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "1970") || strings.Contains(out, "0001") {
		t.Errorf("a null addedAt must not be shown as a date:\n%s", out)
	}
}

func TestSignInsEmptyIsAnEmptyListAndSaysNoneConnected4616(t *testing.T) {
	srv := signInsServer4616(t, 200, `{"data":{"mySignIns":{"signIns":[],"connectable":[],"hasEmail":true}}}`)
	out, _, _ := runSignIns4616(t, srv.URL, true)
	var empty map[string]any
	if err := json.Unmarshal([]byte(out), &empty); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if v, ok := empty["signIns"].([]any); !ok || len(v) != 0 {
		t.Errorf("an empty signIns renders as [], not null: %v", empty["signIns"])
	}
	if v, ok := empty["connectable"].([]any); !ok || len(v) != 0 {
		t.Errorf("an empty connectable renders as [], not null: %v", empty["connectable"])
	}
	text, _, _ := runSignIns4616(t, srv.URL, false)
	if !strings.Contains(text, "No provider sign-ins connected.") || !strings.Contains(text, "Can still connect: none") || !strings.Contains(text, "Email sign-in: yes") {
		t.Errorf("text: %s", text)
	}
}

// Server text is printed terminal-safe: an escape sequence, a bell, DEL, a C1 control (U+009B is a one-character CSI)
// and a tab in any server string reaches the screen as no control character, and stays on its own line.
func TestSignInsServerTextIsPrintedTerminalSafe4616(t *testing.T) {
	evil := "x\x1b[31my\x07z\x7fw\u009bv\tu\r\nnext"
	raw, _ := json.Marshal(map[string]any{"data": map[string]any{"mySignIns": map[string]any{
		"signIns":     []any{map[string]any{"provider": "GIT\x1bHUB", "addedAt": evil, "canDisconnect": false, "disconnectBlockedReason": evil}},
		"connectable": []string{"AP\u009bPLE", "GOO\x7fGLE"}, "hasEmail": false}}})
	srv := signInsServer4616(t, 200, string(raw))
	text, _, _ := runSignIns4616(t, srv.URL, false)
	for _, r := range text {
		if r != '\n' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)) {
			t.Errorf("control character %q in the text output: %q", r, text)
		}
	}
	// header, one row, the reason, email, connect: the evil CR/LF in a cell or the reason adds no line
	if strings.Count(text, "\n") != 5 {
		t.Errorf("want exactly five lines: %q", text)
	}
	js, _, _ := runSignIns4616(t, srv.URL, true)
	if strings.ContainsAny(js, "\x1b\x07\r\x7f\u009b") {
		t.Errorf("--json carries a raw control character: %q", js)
	}
}

// Refusals: each code the server can answer a non-person with is mapped by the usual exit and says whose sign-in it
// needs. FORBIDDEN is what the resolver gives all five (an App key, a user API key, a worker session, a run, an
// impersonation); another code is mapped as it is, with the same line.
func TestSignInsRefusalsSayWhoseSignInItNeeds4616(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		code   string
		want   int
	}{
		"forbidden":                {200, "FORBIDDEN", 8},
		"unauthenticated":          {200, "UNAUTHENTICATED", 3},
		"impersonation read only":  {200, "IMPERSONATION_READ_ONLY", 8},
		"forbidden on a 403":       {403, "FORBIDDEN", 8},
		"unauthenticated on a 401": {401, "UNAUTHENTICATED", 3},
	} {
		t.Run(name, func(t *testing.T) {
			srv := signInsServer4616(t, c.status, `{"errors":[{"message":"Forbidden","extensions":{"code":"`+c.code+`"}}],"data":null}`)
			out, errOut, code := runSignIns4616(t, srv.URL, false)
			if code != c.want {
				t.Fatalf("exit %d (%s%s), want %d", code, out, errOut, c.want)
			}
			if !strings.Contains(errOut, "needs your own sign-in") || !strings.Contains(errOut, "amalit auth login") {
				t.Errorf("the refusal does not say whose sign-in it needs: %q", errOut)
			}
			if out != "" {
				t.Errorf("a refusal prints nothing on stdout in text mode: %q", out)
			}
		})
	}
}

// Other failures keep their own mapping and do not claim a sign-in problem: a 502, and a 403 with no GraphQL code (a
// proxy or a firewall, not the server's refusal of the principal).
func TestSignInsOtherFailuresAreNotBlamedOnTheSignIn4616(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		want   int
	}{
		"bad gateway":        {502, "bad gateway", 7},
		"a proxy's 403":      {403, "<html>blocked by the firewall</html>", 1},
		"a coded other code": {200, `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL_SERVER_ERROR"}}],"data":null}`, 1},
	} {
		t.Run(name, func(t *testing.T) {
			srv := signInsServer4616(t, c.status, c.body)
			_, errOut, code := runSignIns4616(t, srv.URL, false)
			if code != c.want || strings.Contains(errOut, "needs your own sign-in") {
				t.Errorf("exit %d (want %d): %q", code, c.want, errOut)
			}
		})
	}
}

// No sign-in data at all is an error, never an empty list: an empty one would claim the account has no way in.
func TestSignInsAMissingAnswerIsAnErrorNotAnEmptyList4616(t *testing.T) {
	for name, body := range map[string]string{
		"null":         `{"data":{"mySignIns":null}}`,
		"no data":      `{"data":null}`,
		"a null entry": `{"data":{"mySignIns":{"signIns":[null],"connectable":[],"hasEmail":true}}}`,
		"no mySignIns": `{"data":{}}`,
	} {
		for _, js := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				srv := signInsServer4616(t, 200, body)
				out, errOut, code := runSignIns4616(t, srv.URL, js)
				if code != 1 {
					t.Fatalf("json=%v exit %d, stdout %q, stderr %q: want exit 1", js, code, out, errOut)
				}
				if js && !strings.Contains(out, `"error"`) || !js && out != "" {
					t.Fatalf("json=%v: want only the error, got stdout %q", js, out)
				}
				if strings.Contains(out, "signIns") || strings.Contains(out, "hasEmail") {
					t.Errorf("an answer shape reached the output: %q", out)
				}
				if strings.Contains(errOut+out, "No provider sign-ins") || strings.Contains(errOut+out, "Email sign-in") {
					t.Errorf("a claim about the account reached the output: %q", errOut+out)
				}
			})
		}
	}
}

// An argument is refused before any request; several connectable providers are joined with a comma; --json on a refusal
// writes no stdout.
func TestSignInsArgumentsAndJoinAndJSONRefusal4616(t *testing.T) {
	srv := signInsServer4616(t, 200, `{"data":{"mySignIns":{"signIns":[],"connectable":["APPLE","GITHUB","GOOGLE"],"hasEmail":true}}}`)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"auth", "sign-ins", "extra", "--server", srv.URL})
	if err := root.Execute(); err == nil {
		t.Error("an argument must be refused")
	}
	text, _, _ := runSignIns4616(t, srv.URL, false)
	if !strings.Contains(text, "Can still connect: apple, github, google") {
		t.Errorf("connectable not joined: %q", text)
	}
	ref := signInsServer4616(t, 200, `{"errors":[{"message":"Forbidden","extensions":{"code":"FORBIDDEN"}}],"data":null}`)
	out, _, code := runSignIns4616(t, ref.URL, true)
	if code != 8 || !strings.Contains(out, `"error"`) || strings.Contains(out, "signIns") {
		t.Errorf("--json on a refusal: exit %d, stdout %q (only the error object)", code, out)
	}
}
