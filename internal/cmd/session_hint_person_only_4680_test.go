package cmd

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// cli#4680: SessionCredentialHint advised "--as-me" for every refusal of a session-carrying request, including a
// person-only act, where --as-me does not help from a bound worktree (the mint of amalit-server#9604). The refusal that
// names a person-only door now gets a route that works, and any other refusal keeps the hint.

const (
	// What the server's worker-credential surface says for a door a person alone may do (workerCredentialSurface.ts).
	personOnly4680 = `{"data":null,"errors":[{"message":"A worker session's credential may not call %s. A person does this with their own credential.","extensions":{"code":"FORBIDDEN"}}]}`
)

// serverRefusingSessions4680 answers `door` with the person-only refusal when the request carries the session credential,
// and with `ok` when it carries anything else (the person's token), like the server's door. Every other operation goes to
// the bind fixtures. It returns the bound worktree's server URL.
func serverRefusingSessions4680(t *testing.T, door, ok string) string {
	t.Helper()
	inner, _ := recorder4537(t, bindFixtures4537(map[string]string{
		"StartTeamSession": `{"data":{"startSession":` + sessionBody + `,"credential":"` + secret4537 + `","credentialAccepted":true}}}`,
	}))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && strings.Contains(string(body), `"operationName":"CreateUserApiKey"`) {
			if strings.Contains(r.Header.Get("Authorization"), "hdr_wsc_") {
				_, _ = io.WriteString(w, strings.Replace(personOnly4680, "%s", door, 1))
			} else if r.Header.Get(api.SessionHeader) != "" {
				// the door refuses ANY request carrying a session header, the person's token included (--as-me)
				_, _ = io.WriteString(w, `{"data":null,"errors":[{"message":"Forbidden","extensions":{"code":"FORBIDDEN"}}]}`)
			} else {
				_, _ = io.WriteString(w, ok)
			}
			return
		}
		req, _ := http.NewRequest(r.Method, inner.URL+r.URL.Path, strings.NewReader(string(body)))
		req.Header = r.Header.Clone()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func bindTo4680(t *testing.T, server string) {
	t.Helper()
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	teamGitDir(t)
	r := exec4537(t, server, "team", "session", "start", "--as", "Iris", "--tool", "claude-code", "-m", "acme.com::eng-team")
	if r.err != nil {
		t.Fatalf("bind: %v\n%s", r.err, r.errOut)
	}
}

// Red on main: the mint, refused in a bound worktree, said "add --as-me". Now it names the door and the way out. The
// second row is a different person-only door: the hint reads the door the server names, so it is not tied to the mint's
// command or name (the stub answers the mint operation with the other door's refusal).
func TestPersonOnlyRefusalDoesNotAdviseAsMe4680(t *testing.T) {
	for _, door := range []string{"createUserApiKey", "createGrant"} {
		srv := serverRefusingSessions4680(t, door, `{}`)
		bindTo4680(t, srv)
		r := exec4537(t, srv, "auth", "token", "create", "--label", "x")
		if r.err == nil {
			t.Fatalf("%s: the session's request must be refused", door)
		}
		if strings.Contains(r.errOut, "--as-me") {
			t.Errorf("%s: a person-only refusal must not advise --as-me:\n%s", door, r.errOut)
		}
		hint := cmdutil.SessionCredentialHintFor(strings.Replace(personOnly4680, "%s", door, 1))
		if !strings.Contains(r.errOut, " — "+hint) {
			t.Errorf("%s: the refusal ends with the person-only hint %q:\n%s", door, hint, r.errOut)
		}
		if !strings.Contains(hint, "ask the person") || !strings.Contains(hint, "outside a worker worktree") || !strings.Contains(hint, "AMALIT_SESSION_ID") {
			t.Errorf("%s: the hint hands the act to the person and names the route with the session environment unset: %s", door, hint)
		}
		if strings.Count(r.errOut, "this command ran on the worker session's credential") != 1 {
			t.Errorf("%s: the hint is added once:\n%s", door, r.errOut)
		}
		if code := exitCodeFor(r.err); code != exitcode.Forbidden {
			t.Errorf("%s: exit %d, want %d", door, code, exitcode.Forbidden)
		}
	}
}

// The named route is true: the same command, outside a worker worktree (no binding), carries the person's own token and
// the mint succeeds.
func TestPersonOnlyRouteOutsideTheWorktreeWorks4680(t *testing.T) {
	srv := serverRefusingSessions4680(t, "createUserApiKey", `{"data":{"createUserApiKey":{"rawKey":"hdr_user_secret123","userApiKey":`+apiKeyJSON+`}}}`)
	bindTo4680(t, srv)
	t.Setenv(team.GitDirEnv, t.TempDir()) // a directory with no worker binding
	r := exec4537(t, srv, "auth", "token", "create", "--label", "x")
	if r.err != nil {
		t.Fatalf("outside a worker worktree the mint must succeed: %v\n%s", r.err, r.errOut)
	}
	if !strings.Contains(r.out, "hdr_user_secret123") {
		t.Errorf("the mint's key is shown once:\n%s", r.out)
	}
}

// Where the server's refusal is not a person-only verdict, the hint is unchanged, --as-me included: a refusal that names
// the argument, and one that names no door.
func TestOtherSessionRefusalsKeepTheAsMeHint4680(t *testing.T) {
	for _, msg := range []string{
		"A worker session's credential may not call createUserApiKey this way: check its argument session.",
		"Forbidden",
	} {
		srv := serverRefusingSessions4680(t, "x", `{}`)
		_ = srv
		inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(string(b), `"operationName":"CreateUserApiKey"`) {
				_, _ = io.WriteString(w, `{"data":null,"errors":[{"message":"`+msg+`","extensions":{"code":"FORBIDDEN"}}]}`)
				return
			}
			req, _ := http.NewRequest(r.Method, srv+r.URL.Path, strings.NewReader(string(b)))
			req.Header = r.Header.Clone()
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			_, _ = io.Copy(w, resp.Body)
		}))
		t.Cleanup(inner.Close)
		bindTo4680(t, inner.URL)
		r := exec4537(t, inner.URL, "auth", "token", "create", "--label", "x")
		if r.err == nil || !strings.Contains(r.errOut, "add --as-me") {
			t.Errorf("%q: any other session refusal keeps the --as-me hint: err=%v\n%s", msg, r.err, r.errOut)
		}
	}
}

// The claim behind the hint, run: from the bound worktree --as-me does not mint either (the door refuses the session header
// whatever token rides with it), and the refusal then carries no hint at all: the CLI cannot say why a bare Forbidden is one,
// and says nothing rather than advising what it cannot show (review F3).
func TestAsMeDoesNotMintFromABoundWorktree4680(t *testing.T) {
	srv := serverRefusingSessions4680(t, "createUserApiKey", `{"data":{"createUserApiKey":{"rawKey":"hdr_user_secret123","userApiKey":`+apiKeyJSON+`}}}`)
	bindTo4680(t, srv)
	r := exec4537(t, srv, "auth", "token", "create", "--label", "x", "--as-me")
	if r.err == nil || exitCodeFor(r.err) != exitcode.Forbidden {
		t.Fatalf("--as-me from a bound worktree must still be refused (exit %d): %v\n%s", exitcode.Forbidden, r.err, r.errOut)
	}
	if strings.Contains(r.out, "hdr_user_secret123") {
		t.Errorf("nothing is minted:\n%s", r.out)
	}
	if strings.Contains(r.errOut, "worker session's credential") {
		t.Errorf("a refusal of a request that did not carry the session credential gets no session hint:\n%s", r.errOut)
	}
}

// Review F2: leaving the worktree is not enough while AMALIT_SESSION_ID and AMALIT_SESSION_CREDENTIAL name the session, which
// send the credential from any directory. The route the hint names (environment unset too) works; with the environment set
// the same directory is still refused.
func TestPersonOnlyRouteNeedsTheSessionEnvironmentUnset4680(t *testing.T) {
	srv := serverRefusingSessions4680(t, "createUserApiKey", `{"data":{"createUserApiKey":{"rawKey":"hdr_user_secret123","userApiKey":`+apiKeyJSON+`}}}`)
	bindTo4680(t, srv)
	t.Setenv(team.GitDirEnv, t.TempDir()) // outside every worker binding
	t.Setenv(sessioncred.EnvSession, "s-new")
	t.Setenv(sessioncred.EnvCredential, secret4537)
	r := exec4537(t, srv, "auth", "token", "create", "--label", "x")
	if r.err == nil || strings.Contains(r.out, "hdr_user_secret123") {
		t.Fatalf("with the session environment set the credential is still sent from this directory and the mint is refused: %v\n%s", r.err, r.out)
	}
	t.Setenv(sessioncred.EnvSession, "")
	t.Setenv(sessioncred.EnvCredential, "")
	r = exec4537(t, srv, "auth", "token", "create", "--label", "x")
	if r.err != nil || !strings.Contains(r.out, "hdr_user_secret123") {
		t.Fatalf("outside a worktree with the environment unset the mint succeeds: %v\n%s", r.err, r.errOut)
	}
}

// Review F4: a refusal that already carries the person-only hint is not hinted again (the as-me hint had its own guard, its
// text names the flag; this one has none of that text).
func TestPersonOnlyHintIsAddedOnce4680(t *testing.T) {
	refusal := "A worker session's credential may not call createUserApiKey. A person does this with their own credential."
	hint := cmdutil.SessionCredentialHintFor(refusal)
	once := errors.New(refusal + " — " + hint)
	f := &cmdutil.Factory{}
	f.Credentials().Sent(api.CredentialSession) // every credential sent was the session's: the hint applies
	first := withSessionCredentialHint(f, exitcode.Forbidden, errors.New(refusal))
	if !strings.HasSuffix(first.Error(), " — "+hint) {
		t.Fatalf("the first pass appends the person-only hint:\n%v", first)
	}
	if got := withSessionCredentialHint(f, exitcode.Forbidden, first); got.Error() != first.Error() {
		t.Errorf("a second pass leaves it as it is, it does not append the hint twice:\n%v", got)
	}
	if got := withSessionCredentialHint(f, exitcode.Forbidden, once); got.Error() != once.Error() {
		t.Errorf("an already-hinted refusal is returned as it is:\n%v", got)
	}
}

// Review F7: SessionCredentialHintFor over the refusal shapes the server writes (workerCredentialSurface.ts refusalText).
func TestSessionCredentialHintFor4680(t *testing.T) {
	for _, c := range []struct {
		name, refusal string
		personOnly    bool
		door          string
	}{
		{"person-only door", "A worker session's credential may not call createUserApiKey. A person does this with their own credential.", true, "createUserApiKey"},
		{"another door", "A worker session's credential may not call grant_member. A person does this with their own credential.", true, "grant_member"},
		{"argument verdict", "A worker session's credential may not call createUserApiKey this way: check its argument session.", false, ""},
		{"bare", "Forbidden", false, ""},
		{"empty", "", false, ""},
		{"door with a dot", "A worker session's credential may not call a.b. A person does this with their own credential.", false, ""},
	} {
		got := cmdutil.SessionCredentialHintFor(c.refusal)
		if !c.personOnly {
			if got != cmdutil.SessionCredentialHint {
				t.Errorf("%s: want the unchanged hint, got %q", c.name, got)
			}
			continue
		}
		if strings.Contains(got, "--as-me") || !strings.Contains(got, c.door) || !strings.HasPrefix(got, cmdutil.SessionCredentialHintPrefix) {
			t.Errorf("%s: person-only hint wrong: %q", c.name, got)
		}
	}
}
