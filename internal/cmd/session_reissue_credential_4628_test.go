package cmd

import (
	"bytes"
	"encoding/base64"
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
	"time"

	authpkg "github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// cli#4628 slice 1 (amalit-server#8997, Victor's FIT on the issue): a person issues their own lost session credential again.
// The credential reaches the credential store and no stream; the act is the person's (their login, never the session credential);
// in a worker's directory or process it is refused before anything is sent unless --as-person says so.

const newSecret4628 = "hdr_wsc_BRANDNEWSECRET4628"

func reissueAnswer4628(credential string, accepted bool) string {
	cred := "null"
	if credential != "" {
		cred = `"` + credential + `"`
	}
	acc := "false"
	if accepted {
		acc = "true"
	}
	return `{"data":{"reissueSessionCredential":` + sessionBody + `,"credential":` + cred + `,"credentialAccepted":` + acc + `,"sessionWorker":{"appId":"capp100000000000000000000"}}}}`
}

func refusalAnswer4628(code string, ext string) string {
	extra := ""
	if ext != "" {
		extra = "," + ext
	}
	return `{"data":null,"errors":[{"message":"refused","path":["reissueSessionCredential"],"extensions":{"code":"` + code + `"` + extra + `}}]}`
}

func noSecrets4628(t *testing.T, what string, texts ...string) {
	t.Helper()
	for _, s := range texts {
		for _, banned := range []string{newSecret4628, "BRANDNEWSECRET", secret4537, "TOPSECRETVALUE"} {
			if strings.Contains(s, banned) {
				t.Errorf("%s carries %q:\n%s", what, banned, s)
			}
		}
	}
}

// reissueEnv4628 binds a worker on ONE server and returns that same server, so the kept credential is the one a reissue would
// otherwise send: a bind and a reissue on different servers would never let the selector see the kept record (cli#4628 F1).
func reissueEnv4628(t *testing.T, answer string) (bound4537, *httptest.Server, func() []seen4537) {
	t.Helper()
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	dir := teamGitDir(t)
	srv, calls := recorder4537(t, bindFixtures4537(map[string]string{
		"StartTeamSession":         `{"data":{"startSession":` + sessionBody + `,"credential":"` + secret4537 + `","credentialAccepted":true}}}`,
		"ReissueSessionCredential": answer,
	}))
	r := exec4537(t, srv.URL, "team", "session", "start", "--as", "Iris", "--tool", "claude-code", "-m", "acme.com::eng-team")
	if r.err != nil {
		t.Fatalf("bind: %v\n%s", r.err, r.errOut)
	}
	if cred, found := storedCredential4628(t, srv.URL, "s-new"); !found || cred != secret4537 {
		t.Fatalf("the bind kept no credential for this server (found=%v): the pins below would be vacuous", found)
	}
	// a command in the bound worktree sends the kept credential, so only --as-person can make a request carry the login
	if r := exec4537(t, srv.URL, "memory", "ls", "--json"); r.err != nil || lastAuth4537(calls(), "Memories") != "Bearer "+secret4537 {
		t.Fatalf("the bound worktree must send the kept credential for other commands: %v", r.err)
	}
	return bound4537{run: r, server: srv.URL, calls: calls, dir: dir}, srv, calls
}

func storedCredential4628(t *testing.T, server, sessionID string) (string, bool) {
	t.Helper()
	st, err := sessioncred.Default()
	if err != nil {
		t.Fatal(err)
	}
	rec, found, err := st.Load(server, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Credential.Reveal(), found
}

func reissueCalls4628(calls []seen4537) (n int) {
	for _, c := range calls {
		if c.Op == "ReissueSessionCredential" || c.Op == "ResumeTeamSession" {
			n++
		}
	}
	return n
}

// In a directory bound to a worker, both slice-1 commands without --as-person are refused before anything is sent.
func TestReissueIsRefusedInAWorkersDirectoryWithoutAsPerson4628(t *testing.T) {
	b, srv, calls := reissueEnv4628(t, reissueAnswer4628(newSecret4628, true))
	before := len(calls())
	for name, args := range map[string][]string{
		"reissue-credential":      {"team", "session", "reissue-credential", "--yes"},
		"start --credential-lost": {"team", "session", "start", "--credential-lost"},
	} {
		t.Run(name, func(t *testing.T) {
			r := exec4537(t, srv.URL, args...)
			if exitCodeFor(r.err) != exitcode.Usage || !strings.Contains(r.err.Error(), "--as-person") {
				t.Fatalf("want exit 2 naming --as-person, got %d: %v", exitCodeFor(r.err), r.err)
			}
			for _, c := range calls()[before:] {
				t.Logf("request after the refusal: %s", c.Op)
			}
			if got := reissueCalls4628(calls()[before:]); got != 0 {
				t.Fatalf("a refused act sent %d request(s)", got)
			}
		})
	}
	_ = b
}

// A process that runs as a worker (the host's environment) is the same caller, even outside any binding.
func TestReissueIsRefusedInAWorkersProcessWithoutAsPerson4628(t *testing.T) {
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	teamGitDir(t)
	t.Setenv(sessioncred.EnvSession, "s-new")
	srv, calls := recorder4537(t, bindFixtures4537(map[string]string{"ReissueSessionCredential": reissueAnswer4628(newSecret4628, true)}))
	for _, args := range [][]string{
		{"team", "session", "reissue-credential", "--session", "s-new", "--yes"},
		{"team", "session", "start", "--credential-lost"},
	} {
		r := exec4537(t, srv.URL, args...)
		if exitCodeFor(r.err) != exitcode.Usage {
			t.Fatalf("%v: want exit 2, got %d: %v", args, exitCodeFor(r.err), r.err)
		}
	}
	if n := reissueCalls4628(calls()); n != 0 {
		t.Fatalf("%d request(s) sent", n)
	}
}

// With --as-person the request carries the person's login, never the session credential; the new credential reaches the
// store and no stream, on stdout, --json and stderr alike.
func TestReissueKeepsTheCredentialAndShowsItNowhere4628(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		b, srv, calls := reissueEnv4628(t, reissueAnswer4628(newSecret4628, true))
		args := []string{"team", "session", "reissue-credential", "--as-person", "--yes"}
		if asJSON {
			args = append(args, "--json")
		}
		r := exec4537(t, srv.URL, args...)
		if r.err != nil {
			t.Fatalf("reissue: %v\n%s", r.err, r.errOut)
		}
		if got := lastAuth4537(calls(), "ReissueSessionCredential"); got != "Bearer "+person4537 {
			t.Errorf("the reissue must carry the person's login, sent %q", got)
		}
		cred, found := storedCredential4628(t, srv.URL, "s-new")
		if !found || cred != newSecret4628 {
			t.Fatalf("the new credential is not in the store (found=%v)", found)
		}
		noSecrets4628(t, "stdout", r.out)
		noSecrets4628(t, "stderr", r.errOut)
		noSecrets4628(t, "the worktree and state outside the store", dirText4537(t, b.dir))
		if asJSON {
			var d map[string]any
			if err := json.Unmarshal([]byte(r.out), &d); err != nil {
				t.Fatalf("--json: %v\n%s", err, r.out)
			}
			if d["sessionId"] != "s-new" || d["credentialReissued"] != true || d["credentialKept"] != true {
				t.Errorf("--json = %v", d)
			}
			for k := range d {
				if strings.Contains(strings.ToLower(k), "credential") && k != "credentialReissued" && k != "credentialKept" && k != "credentialAccepted" {
					t.Errorf("--json has a field %q that could hold the credential", k)
				}
			}
		}
	}
}

// The person's login is sent even when a session credential is stored for the bound session, and a refusal under it ends the
// command: it is printed as the server sent it and never retried under another identity.
func TestReissueRefusalsAreFinalAndLeakNothing4628(t *testing.T) {
	cases := []struct {
		name, code, ext string
		exit            int
		contains        string
	}{
		{"forbidden", "FORBIDDEN", "", exitcode.Forbidden, "not permitted"},
		{"no such session", "SESSION_NOT_FOUND", "", exitcode.NotFound, "no open worker session of yours"},
		{"held by someone else now", "CREDENTIAL_NOT_REISSUED", `"reason":"hold-changed"`, exitcode.Conflict, "whoever manages the App"},
		{"may not hold", "CREDENTIAL_NOT_REISSUED", `"reason":"holder-may-not-hold"`, exitcode.Conflict, "whoever manages the App"},
		{"session ended", "CREDENTIAL_NOT_REISSUED", `"reason":"session-ended"`, exitcode.Conflict, "bind the worker again"},
		{"host launched", "CREDENTIAL_NOT_REISSUED", `"reason":"host-launched"`, exitcode.Conflict, "not by your login"},
		{"no credential", "CREDENTIAL_NOT_REISSUED", `"reason":"no-credential"`, exitcode.Conflict, "no credential to issue"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, srv, calls := reissueEnv4628(t, refusalAnswer4628(c.code, c.ext))
			r := exec4537(t, srv.URL, "team", "session", "reissue-credential", "--as-person", "--yes")
			if exitCodeFor(r.err) != c.exit {
				t.Fatalf("exit = %d (%v), want %d", exitCodeFor(r.err), r.err, c.exit)
			}
			if !strings.Contains(strings.ToLower(r.err.Error()), strings.ToLower(c.contains)) {
				t.Errorf("the refusal lacks %q: %v", c.contains, r.err)
			}
			if strings.Contains(r.err.Error(), "start --as <worker>") && strings.Contains(c.ext, "hold") {
				t.Errorf("a refusal for a lost hold must not suggest a bind that would be refused: %v", r.err)
			}
			n := 0
			for _, call := range calls() {
				if call.Op == "ReissueSessionCredential" {
					n++
					if call.Auth != "Bearer "+person4537 {
						t.Errorf("sent %q, want the person's login", call.Auth)
					}
				}
			}
			if n != 1 {
				t.Errorf("a refusal is final: %d reissue requests", n)
			}
			noSecrets4628(t, "the error", r.err.Error(), r.errOut, r.out)
			if cred, _ := storedCredential4628(t, srv.URL, "s-new"); cred == newSecret4628 {
				t.Error("a refused reissue stored a credential")
			}
		})
	}
}

// An impersonation, a worker session credential and an App key are refused before anything is sent.
func TestReissueRefusesTheWrongCallerBeforeSending4628(t *testing.T) {
	for name, token := range map[string]string{"an App key": "hdr_app_test", "a session credential": secret4537} {
		t.Run(name, func(t *testing.T) {
			isolate4537(t)
			teamGitDir(t)
			srv, calls := recorder4537(t, bindFixtures4537(map[string]string{"ReissueSessionCredential": reissueAnswer4628(newSecret4628, true)}))
			// testFactory pins its own person token, so the wrong caller's token goes in after it
			f, out := testFactory(t)
			t.Setenv("AMALIT_TOKEN", token)
			root := NewRootCmd(f)
			root.SetArgs([]string{"team", "session", "reissue-credential", "--session", "s-new", "--as-person", "--yes", "--server", srv.URL})
			err := root.Execute()
			stderr, _ := capturedText(f.IOStreams.ErrOut)
			r := run4537{out: out.String(), errOut: stderr, err: err}
			if exitCodeFor(r.err) != exitcode.Forbidden {
				t.Fatalf("exit = %d (%v), want %d", exitCodeFor(r.err), r.err, exitcode.Forbidden)
			}
			if n := reissueCalls4628(calls()); n != 0 {
				t.Fatalf("%d request(s) sent", n)
			}
			noSecrets4628(t, "the error", r.err.Error(), r.errOut)
		})
	}
}

// --dry-run sends nothing and keeps nothing; no --yes without a terminal is a usage error with nothing sent.
func TestReissueDryRunAndConfirmationSendNothing4628(t *testing.T) {
	_, srv, calls := reissueEnv4628(t, reissueAnswer4628(newSecret4628, true))
	before := len(calls())
	r := exec4537(t, srv.URL, "team", "session", "reissue-credential", "--as-person", "--dry-run")
	if r.err != nil || !strings.Contains(r.out, "Nothing was sent") {
		t.Fatalf("dry run: %v\n%s", r.err, r.out)
	}
	r = exec4537(t, srv.URL, "team", "session", "reissue-credential", "--as-person")
	if exitCodeFor(r.err) != exitcode.Usage {
		t.Fatalf("no --yes without a terminal: exit %d (%v), want 2", exitCodeFor(r.err), r.err)
	}
	if got := reissueCalls4628(calls()[before:]); got != 0 {
		t.Fatalf("%d request(s) sent", got)
	}
}

// A lost answer is exit 7, "may already be rotated", and keeps nothing.
func TestReissueLostAnswerIsUnknownAndKeepsNothing4628(t *testing.T) {
	b := bind4537(t, true)
	inner, _ := captureGraphQL(t, bindFixtures4537(nil))
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var q struct {
			OperationName string `json:"operationName"`
		}
		_ = json.Unmarshal(body, &q)
		if q.OperationName == "ReissueSessionCredential" {
			mu.Lock()
			hits++
			mu.Unlock()
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close()
			return
		}
		req, _ := http.NewRequest(r.Method, inner.URL+r.URL.Path, bytes.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	r := exec4537(t, srv.URL, "team", "session", "reissue-credential", "--as-person", "--yes")
	if exitCodeFor(r.err) != exitcode.Unavailable || !strings.Contains(r.err.Error(), "may already be refused") {
		t.Fatalf("a lost answer is unknown (exit 7): %d %v", exitCodeFor(r.err), r.err)
	}
	if cred, _ := storedCredential4628(t, srv.URL, "s-new"); cred == newSecret4628 {
		t.Error("kept a credential that never arrived")
	}
	_ = b
}

// A credential that is answered and cannot be kept is lost: exit 1, said, and never printed as a fallback.
func TestReissueThatCannotBeKeptFailsAndPrintsNothing4628(t *testing.T) {
	b, srv, _ := reissueEnv4628(t, reissueAnswer4628(newSecret4628, true))
	// the store's directory becomes a plain file, so a record cannot be written
	state := os.Getenv("XDG_STATE_HOME")
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(blocked, "under"))
	_ = state
	r := exec4537(t, srv.URL, "team", "session", "reissue-credential", "--session", "s-new", "--as-person", "--yes")
	if exitCodeFor(r.err) != exitcode.Error || !strings.Contains(r.err.Error(), "could not be kept") {
		t.Fatalf("want exit 1 saying it could not be kept, got %d: %v", exitCodeFor(r.err), r.err)
	}
	noSecrets4628(t, "the error", r.err.Error(), r.errOut, r.out)
	_ = b
}

// Credentials not accepted: the answer carries none, nothing is kept, exit 0, and the output says so.
func TestReissueWithCredentialsNotAcceptedKeepsNothing4628(t *testing.T) {
	_, srv, _ := reissueEnv4628(t, reissueAnswer4628("", false))
	r := exec4537(t, srv.URL, "team", "session", "reissue-credential", "--as-person", "--yes", "--json")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.errOut)
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(r.out), &d); err != nil {
		t.Fatal(err)
	}
	if d["credentialKept"] != false || d["credentialReissued"] != false {
		t.Errorf("--json = %v", d)
	}
	if !strings.Contains(r.errOut, "does not accept session credentials") {
		t.Errorf("stderr must say none was issued: %s", r.errOut)
	}
}

// --credential-lost belongs to the resume form: not with --as or a grant; --as-person means nothing without it.
func TestStartCredentialLostFlagRules4628(t *testing.T) {
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	teamGitDir(t)
	srv, calls := recorder4537(t, resumeStubs("STARTED"))
	for name, args := range map[string][]string{
		"with --as":       {"team", "session", "start", "--as", "Iris", "--credential-lost", "--as-person"},
		"with a grant":    {"team", "session", "start", "--launch-grant", "g", "--credential-lost", "--as-person"},
		"as-person alone": {"team", "session", "start", "--as-person"},
	} {
		t.Run(name, func(t *testing.T) {
			r := exec4537(t, srv.URL, args...)
			if exitCodeFor(r.err) != exitcode.Usage {
				t.Fatalf("exit %d (%v), want 2", exitCodeFor(r.err), r.err)
			}
		})
	}
	if n := reissueCalls4628(calls()); n != 0 {
		t.Fatalf("%d request(s) sent", n)
	}
}

// A resume sends credentialLost: true only with the flag, as the person; without it the key is omitted (never null).
func TestResumeSendsCredentialLostOnlyWithTheFlag4628(t *testing.T) {
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	teamGitDir(t)
	srv, calls := captureGraphQL(t, resumeStubs("CHOOSE"))
	for _, c := range []struct {
		args []string
		want any
	}{
		{[]string{"team", "session", "start", "--credential-lost"}, true},
		{[]string{"team", "session", "start"}, nil},
	} {
		exec4537(t, srv.URL, c.args...)
		in := resumeInput(t, calls["ResumeTeamSession"])
		got, present := in["credentialLost"]
		if c.want == nil && present {
			t.Errorf("without the flag credentialLost must be omitted, got %v", got)
		}
		if c.want != nil && got != c.want {
			t.Errorf("--credential-lost sends %v, want %v", got, c.want)
		}
	}
}

// A resume with --credential-lost keeps the credential it is answered, in the store only.
func TestResumeCredentialLostKeepsTheAnsweredCredential4628(t *testing.T) {
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	teamGitDir(t)
	answered := strings.TrimSuffix(startedSessionJSON, "}") + `,"credential":"` + newSecret4628 + `","credentialAccepted":true}`
	stubs := resumeStubs("STARTED")
	stubs["ResumeTeamSession"] = `{"data":{"resumeSession":{"outcome":"STARTED","session":` + answered + `,"candidates":[]}}}`
	srv, calls := recorder4537(t, stubs)
	r := exec4537(t, srv.URL, "team", "session", "start", "--credential-lost")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.errOut)
	}
	if got := lastAuth4537(calls(), "ResumeTeamSession"); got != "Bearer "+person4537 {
		t.Errorf("the resume must carry the person's login, sent %q", got)
	}
	noSecrets4628(t, "stdout", r.out)
	noSecrets4628(t, "stderr", r.errOut)
	id := ""
	var s struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(startedSessionJSON), &s)
	id = s.ID
	if cred, found := storedCredential4628(t, srv.URL, id); !found || cred != newSecret4628 {
		t.Fatalf("the credential is not in the store (found=%v)", found)
	}
}

// F4: credentials accepted but none answered is a failure that says to run it again, never a silent success.
func TestReissueAcceptedButNoCredentialFails4628(t *testing.T) {
	_, srv, _ := reissueEnv4628(t, reissueAnswer4628("", true))
	r := exec4537(t, srv.URL, "team", "session", "reissue-credential", "--as-person", "--yes")
	if exitCodeFor(r.err) != exitcode.Error || !strings.Contains(r.err.Error(), "Run the command again") {
		t.Fatalf("want exit 1 saying to run it again, got %d: %v", exitCodeFor(r.err), r.err)
	}
}

// F4: a partial answer (data with errors) that carries the rotated credential keeps it, and still fails.
func TestReissuePartialAnswerKeepsTheRotatedCredential4628(t *testing.T) {
	partial := strings.TrimSuffix(reissueAnswer4628(newSecret4628, true), "}")
	partial += `,"errors":[{"message":"late failure","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`
	_, srv, _ := reissueEnv4628(t, partial)
	r := exec4537(t, srv.URL, "team", "session", "reissue-credential", "--as-person", "--yes")
	if r.err == nil {
		t.Fatal("a partial answer with an error must fail")
	}
	if cred, _ := storedCredential4628(t, srv.URL, "s-new"); cred != newSecret4628 {
		t.Error("the rotated credential of a partial answer was dropped")
	}
	noSecrets4628(t, "the error", r.err.Error(), r.errOut, r.out)
}

// F3: a resume with --credential-lost whose credential cannot be kept fails, and prints nothing.
func TestResumeCredentialLostThatCannotBeKeptFails4628(t *testing.T) {
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	teamGitDir(t)
	answered := strings.TrimSuffix(startedSessionJSON, "}") + `,"credential":"` + newSecret4628 + `","credentialAccepted":true}`
	stubs := resumeStubs("STARTED")
	stubs["ResumeTeamSession"] = `{"data":{"resumeSession":{"outcome":"STARTED","session":` + answered + `,"candidates":[]}}}`
	srv, _ := recorder4537(t, stubs)
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(blocked, "under"))
	r := exec4537(t, srv.URL, "team", "session", "start", "--credential-lost")
	if r.err == nil || !strings.Contains(r.err.Error(), "could not be kept") {
		t.Fatalf("want a failure saying it could not be kept, got %v", r.err)
	}
	noSecrets4628(t, "output", r.err.Error(), r.errOut, r.out)
}

// F2: an impersonation is refused before anything is sent, even with --as-person.
func TestReissueRefusesAnImpersonationBeforeSending4628(t *testing.T) {
	b, _, calls := reissueEnv4628(t, reissueAnswer4628(newSecret4628, true))
	before := len(calls())
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d,"imp":{"sid":"x","act":"a","org":"o"}}`, time.Now().Add(time.Hour).Unix())))
	imp := "e30." + payload + ".sig"
	f, _ := testFactory(t)
	t.Setenv("AMALIT_TOKEN", "")
	f.TokenStoreFn = func() store.Store { return memStore{authpkg.ImpersonationKey(b.server): imp} }
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "reissue-credential", "--as-person", "--yes", "--server", b.server})
	err := root.Execute()
	if exitCodeFor(err) != exitcode.Forbidden {
		t.Fatalf("exit = %d (%v), want %d", exitCodeFor(err), err, exitcode.Forbidden)
	}
	if n := reissueCalls4628(calls()[before:]); n != 0 {
		t.Fatalf("%d request(s) sent", n)
	}
}

// BLIND F1: a --credential-lost resume whose answer carries no credential says so, as reissue-credential does.
func TestResumeCredentialLostWithNoCredentialSaysSo4628(t *testing.T) {
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	teamGitDir(t)
	srv, _ := recorder4537(t, resumeStubs("STARTED"))
	r := exec4537(t, srv.URL, "team", "session", "start", "--credential-lost")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.errOut)
	}
	if !strings.Contains(r.errOut, "does not accept session credentials") {
		t.Errorf("stderr must say none was issued: %s", r.errOut)
	}
}
