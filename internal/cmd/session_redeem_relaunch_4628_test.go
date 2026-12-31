package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// cli#4628 slice 2 (amalit-server#8997): the agent a host relaunches redeems its relaunch grant. The grant comes from the
// environment only, the request carries NO bearer, the grant is never sent twice, and the new credential reaches the store only.

const (
	relaunchGrant4628 = "rlg-SECRET-GRANT-4628"
	relaunchHost4628  = "host-4628"
)

type req4628 struct {
	Op, Auth string
	Vars     map[string]any
}

// relaunchServer4628 answers by operation name and records every POST with its Authorization header and variables.
func relaunchServer4628(t *testing.T, answers map[string]string, hang string) (*httptest.Server, func() []req4628) {
	t.Helper()
	var mu sync.Mutex
	var seen []req4628
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var q struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(body, &q)
		if r.Method == http.MethodPost {
			mu.Lock()
			seen = append(seen, req4628{q.OperationName, r.Header.Get("Authorization"), q.Variables})
			mu.Unlock()
		}
		if q.OperationName == hang {
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answers[q.OperationName])
	}))
	t.Cleanup(srv.Close)
	return srv, func() []req4628 { mu.Lock(); defer mu.Unlock(); return append([]req4628(nil), seen...) }
}

func relaunchAnswer4628(credential string, accepted bool) string {
	cred := "null"
	if credential != "" {
		cred = `"` + credential + `"`
	}
	acc := "false"
	if accepted {
		acc = "true"
	}
	return `{"data":{"redeemRelaunchGrant":` + sessionBody + `,"credential":` + cred + `,"credentialAccepted":` + acc + `,"sessionWorker":{"appId":"capp100000000000000000000"}}}}`
}

func relaunchErr4628(code, ext string) string {
	extra := ""
	if ext != "" {
		extra = "," + ext
	}
	return `{"data":null,"errors":[{"message":"refused","path":["redeemRelaunchGrant"],"extensions":{"code":"` + code + `"` + extra + `}}]}`
}

// relaunchEnv4628 is the agent's environment as the host sets it, with a login and a session credential present too: neither
// may be sent.
func relaunchEnv4628(t *testing.T) {
	t.Helper()
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	t.Setenv(EnvRelaunchGrantForTest4628, relaunchGrant4628)
	t.Setenv(sessioncred.EnvHostID, relaunchHost4628)
	t.Setenv(sessioncred.EnvSession, "s-new")
	t.Setenv(sessioncred.EnvCredential, secret4537)
	teamGitDir(t)
}

const EnvRelaunchGrantForTest4628 = "AMALIT_RELAUNCH_GRANT"

func noLeak4628(t *testing.T, what string, texts ...string) {
	t.Helper()
	for _, s := range texts {
		for _, banned := range []string{relaunchGrant4628, "SECRET-GRANT", newSecret4628, "BRANDNEWSECRET", secret4537} {
			if strings.Contains(s, banned) {
				t.Errorf("%s carries %q:\n%s", what, banned, s)
			}
		}
	}
}

func redeemCalls4628(calls []req4628) (n int) {
	for _, c := range calls {
		if c.Op == "RedeemRelaunchGrant" {
			n++
		}
	}
	return n
}

// Success: no bearer is sent although a login and a session credential are in the environment; the grant rides in the request
// body once; the credential is in the store and no stream.
func TestRedeemRelaunchSendsNoBearerAndKeepsTheCredential4628(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		relaunchEnv4628(t)
		srv, calls := relaunchServer4628(t, map[string]string{"RedeemRelaunchGrant": relaunchAnswer4628(newSecret4628, true)}, "")
		args := []string{"team", "session", "redeem-relaunch"}
		if asJSON {
			args = append(args, "--json")
		}
		r := exec4537(t, srv.URL, args...)
		if r.err != nil {
			t.Fatalf("redeem: %v\n%s", r.err, r.errOut)
		}
		got := calls()
		if redeemCalls4628(got) != 1 || len(got) != 1 {
			t.Fatalf("want exactly one request, got %v", got)
		}
		if got[0].Auth != "" {
			t.Errorf("the redeem carried an Authorization header %q: it must carry none", got[0].Auth)
		}
		in, _ := got[0].Vars["input"].(map[string]any)
		if in["relaunchGrant"] != relaunchGrant4628 || in["hostId"] != relaunchHost4628 || in["sessionId"] != "s-new" {
			t.Errorf("input = %v", in)
		}
		if cred, found := storedCredential4628(t, srv.URL, "s-new"); !found || cred != newSecret4628 {
			t.Fatalf("the credential is not in the store (found=%v)", found)
		}
		noLeak4628(t, "stdout", r.out)
		noLeak4628(t, "stderr", r.errOut)
		if os.Getenv(EnvRelaunchGrantForTest4628) != "" {
			t.Error("the grant stays in this process's environment for children to inherit")
		}
		if asJSON {
			var d map[string]any
			if err := json.Unmarshal([]byte(r.out), &d); err != nil || d["credentialKept"] != true || d["sessionId"] != "s-new" {
				t.Errorf("--json = %v (%v)", d, err)
			}
		}
	}
}

// There is no flag for the grant, and a missing variable is a usage error with nothing sent.
func TestRedeemRelaunchTakesNoFlagAndNeedsItsEnvironment4628(t *testing.T) {
	relaunchEnv4628(t)
	srv, calls := relaunchServer4628(t, map[string]string{"RedeemRelaunchGrant": relaunchAnswer4628(newSecret4628, true)}, "")
	for _, args := range [][]string{
		{"team", "session", "redeem-relaunch", "--grant", relaunchGrant4628},
		{"team", "session", "redeem-relaunch", "--relaunch-grant", relaunchGrant4628},
		{"team", "session", "redeem-relaunch", "--as-person"},
	} {
		r := exec4537(t, srv.URL, args...)
		if exitCodeFor(r.err) != exitcode.Usage {
			t.Errorf("%v: exit %d (%v), want 2", args, exitCodeFor(r.err), r.err)
		}
		noLeak4628(t, "the refusal", r.err.Error(), r.errOut)
	}
	for _, name := range []string{EnvRelaunchGrantForTest4628, sessioncred.EnvHostID, sessioncred.EnvSession} {
		relaunchEnv4628(t)
		t.Setenv(name, "")
		r := exec4537(t, srv.URL, "team", "session", "redeem-relaunch")
		if exitCodeFor(r.err) != exitcode.Usage || !strings.Contains(r.err.Error(), name) {
			t.Errorf("without %s: exit %d (%v), want 2 naming it", name, exitCodeFor(r.err), r.err)
		}
	}
	if n := len(calls()); n != 0 {
		t.Fatalf("%d request(s) sent", n)
	}
}

// A plain-http server is refused before the grant is sent.
func TestRedeemRelaunchRefusesPlainHTTPBeforeSending4628(t *testing.T) {
	relaunchEnv4628(t)
	r := exec4537(t, "http://example.com", "team", "session", "redeem-relaunch")
	if r.err == nil {
		t.Fatal("a plain-http server must be refused")
	}
	noLeak4628(t, "the refusal", r.err.Error(), r.errOut, r.out)
}

// A lost answer: exactly one request, exit 7, the grant may be spent and nothing was sent again, nothing is kept.
func TestRedeemRelaunchLostAnswerIsNeverResent4628(t *testing.T) {
	relaunchEnv4628(t)
	srv, calls := relaunchServer4628(t, nil, "RedeemRelaunchGrant")
	r := exec4537(t, srv.URL, "team", "session", "redeem-relaunch")
	if exitCodeFor(r.err) != exitcode.Unavailable || !strings.Contains(r.err.Error(), "may be spent") || !strings.Contains(r.err.Error(), "nothing was sent again") {
		t.Fatalf("a lost answer is unknown (exit 7): %d %v", exitCodeFor(r.err), r.err)
	}
	if n := redeemCalls4628(calls()); n != 1 {
		t.Fatalf("the grant was sent %d times, want 1", n)
	}
	if _, found := storedCredential4628(t, srv.URL, "s-new"); found {
		t.Error("kept a credential that never arrived")
	}
	noLeak4628(t, "the error", r.err.Error(), r.errOut, r.out)
}

// Every refusal is final: one request, the code, the advice, no grant or credential anywhere.
func TestRedeemRelaunchRefusalsAreFinalAndLeakNothing4628(t *testing.T) {
	cases := []struct {
		name, code, ext string
		exit            int
		contains        string
	}{
		{"grant invalid", "LAUNCH_GRANT_INVALID", "", exitcode.Conflict, "not good"},
		{"credentials off", "LAUNCH_REDEEM_UNAVAILABLE", "", exitcode.Unavailable, "grant is unspent"},
		{"a bearer was presented", "REDEEM_TAKES_NO_BEARER", "", exitcode.Error, "bearer"},
		{"hold changed", "RELAUNCH_REFUSED", `"reason":"hold-changed"`, exitcode.Conflict, "whoever manages the App"},
		{"holder may not hold", "RELAUNCH_REFUSED", `"reason":"holder-may-not-hold"`, exitcode.Conflict, "whoever manages the App"},
		{"permission withdrawn", "RELAUNCH_REFUSED", `"reason":"host-permission-withdrawn"`, exitcode.Conflict, "host consent give"},
		{"session ended", "RELAUNCH_REFUSED", `"reason":"session-ended"`, exitcode.Conflict, "binds the worker again"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			relaunchEnv4628(t)
			srv, calls := relaunchServer4628(t, map[string]string{"RedeemRelaunchGrant": relaunchErr4628(c.code, c.ext)}, "")
			r := exec4537(t, srv.URL, "team", "session", "redeem-relaunch")
			if exitCodeFor(r.err) != c.exit {
				t.Fatalf("exit = %d (%v), want %d", exitCodeFor(r.err), r.err, c.exit)
			}
			if !strings.Contains(r.err.Error(), c.contains) {
				t.Errorf("the refusal lacks %q: %v", c.contains, r.err)
			}
			if c.code == "LAUNCH_REDEEM_UNAVAILABLE" && !strings.Contains(r.err.Error(), "does not promise the session continues") {
				t.Errorf("credentials off must not promise the session continues: %v", r.err)
			}
			if strings.Contains(c.ext, "hold") && strings.Contains(r.err.Error(), "start --as") {
				t.Errorf("a lost hold must not suggest a bind that would be refused: %v", r.err)
			}
			if n := redeemCalls4628(calls()); n != 1 || len(calls()) != 1 {
				t.Errorf("a refusal is final: %d requests", len(calls()))
			}
			noLeak4628(t, "the error", r.err.Error(), r.errOut, r.out)
		})
	}
}

// A credential that is answered and cannot be kept is lost: exit 1, said, and never printed.
func TestRedeemRelaunchThatCannotBeKeptFailsAndPrintsNothing4628(t *testing.T) {
	relaunchEnv4628(t)
	srv, calls := relaunchServer4628(t, map[string]string{"RedeemRelaunchGrant": relaunchAnswer4628(newSecret4628, true)}, "")
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(blocked, "under"))
	r := exec4537(t, srv.URL, "team", "session", "redeem-relaunch")
	if exitCodeFor(r.err) != exitcode.Error || !strings.Contains(r.err.Error(), "could not be kept") {
		t.Fatalf("want exit 1 saying it could not be kept, got %d: %v", exitCodeFor(r.err), r.err)
	}
	// BLIND F1: the grant is spent, so the advice is the person's reissue, never "run the command again"
	if !strings.Contains(r.err.Error(), "reissue-credential --as-person") || strings.Contains(r.err.Error(), "Run the command again") {
		t.Errorf("the recovery of a spent grant is a person's reissue: %v", r.err)
	}
	if redeemCalls4628(calls()) != 1 {
		t.Errorf("sent %d times", redeemCalls4628(calls()))
	}
	noLeak4628(t, "output", r.err.Error(), r.errOut, r.out)
}

// BLIND F1: a credential answered as accepted but absent also names the person's reissue, not a second redeem.
func TestRedeemRelaunchAcceptedButNoCredentialNamesTheReissue4628(t *testing.T) {
	relaunchEnv4628(t)
	srv, calls := relaunchServer4628(t, map[string]string{"RedeemRelaunchGrant": relaunchAnswer4628("", true)}, "")
	r := exec4537(t, srv.URL, "team", "session", "redeem-relaunch")
	if exitCodeFor(r.err) != exitcode.Error || !strings.Contains(r.err.Error(), "reissue-credential --as-person") || strings.Contains(r.err.Error(), "Run the command again") {
		t.Fatalf("exit %d: %v", exitCodeFor(r.err), r.err)
	}
	if redeemCalls4628(calls()) != 1 {
		t.Errorf("sent %d times", redeemCalls4628(calls()))
	}
}

// BLIND F2: a grant is the launched server's: a selected server that differs sends nothing.
func TestRedeemRelaunchRefusesAServerThatIsNotTheLaunchedOne4628(t *testing.T) {
	relaunchEnv4628(t)
	srv, calls := relaunchServer4628(t, map[string]string{"RedeemRelaunchGrant": relaunchAnswer4628(newSecret4628, true)}, "")
	t.Setenv("AMALIT_LAUNCHED_SERVER", "https://launched.example.com")
	r := exec4537(t, srv.URL, "team", "session", "redeem-relaunch")
	if exitCodeFor(r.err) != exitcode.Usage {
		t.Fatalf("exit %d (%v), want 2", exitCodeFor(r.err), r.err)
	}
	if len(calls()) != 0 {
		t.Fatalf("%d request(s) sent", len(calls()))
	}
	noLeak4628(t, "the refusal", r.err.Error(), r.errOut)
}

// LOCAL F1: an unmapped error whose message echoes the grant is redacted.
func TestRedeemRelaunchGenericErrorRedactsTheGrant4628(t *testing.T) {
	relaunchEnv4628(t)
	echo := `{"data":null,"errors":[{"message":"boom ` + relaunchGrant4628 + `","path":["redeemRelaunchGrant"],"extensions":{"code":"SOMETHING_ELSE"}}]}`
	srv, _ := relaunchServer4628(t, map[string]string{"RedeemRelaunchGrant": echo}, "")
	r := exec4537(t, srv.URL, "team", "session", "redeem-relaunch")
	if r.err == nil {
		t.Fatal("an unmapped error must fail")
	}
	noLeak4628(t, "the error", r.err.Error(), r.errOut, r.out)
}

// An answer that carries no credential while the server accepts none keeps nothing, says so, and exits 0.
func TestRedeemRelaunchWithCredentialsNotAcceptedKeepsNothing4628(t *testing.T) {
	relaunchEnv4628(t)
	srv, _ := relaunchServer4628(t, map[string]string{"RedeemRelaunchGrant": relaunchAnswer4628("", false)}, "")
	r := exec4537(t, srv.URL, "team", "session", "redeem-relaunch", "--json")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.errOut)
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(r.out), &d); err != nil || d["credentialKept"] != false {
		t.Errorf("--json = %v (%v)", d, err)
	}
	if !strings.Contains(r.errOut, "does not accept session credentials") {
		t.Errorf("stderr must say none was issued: %s", r.errOut)
	}
}
