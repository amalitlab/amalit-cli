package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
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
func serverRefusingSessions4680(t *testing.T, op, door, ok string) string {
	t.Helper()
	inner, _ := recorder4537(t, bindFixtures4537(map[string]string{
		"StartTeamSession": `{"data":{"startSession":` + sessionBody + `,"credential":"` + secret4537 + `","credentialAccepted":true}}}`,
	}))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && strings.Contains(string(body), `"operationName":"`+op+`"`) {
			if strings.Contains(r.Header.Get("Authorization"), "hdr_wsc_") {
				_, _ = io.WriteString(w, strings.Replace(personOnly4680, "%s", door, 1))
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
		srv := serverRefusingSessions4680(t, "CreateUserApiKey", door, `{}`)
		bindTo4680(t, srv)
		r := exec4537(t, srv, "auth", "token", "create", "--label", "x")
		if r.err == nil {
			t.Fatalf("%s: the session's request must be refused", door)
		}
		if strings.Contains(r.errOut, "--as-me") {
			t.Errorf("%s: a person-only refusal must not advise --as-me:\n%s", door, r.errOut)
		}
		if !strings.Contains(r.errOut, door) || !strings.Contains(r.errOut, "outside a worker worktree") || !strings.Contains(r.errOut, "login session") {
			t.Errorf("%s: the hint names the door and the route that works:\n%s", door, r.errOut)
		}
	}
}

// The named route is true: the same command, outside a worker worktree (no binding), carries the person's own token and
// the mint succeeds.
func TestPersonOnlyRouteOutsideTheWorktreeWorks4680(t *testing.T) {
	srv := serverRefusingSessions4680(t, "CreateUserApiKey", "createUserApiKey", `{"data":{"createUserApiKey":{"rawKey":"hdr_user_secret123","userApiKey":`+apiKeyJSON+`}}}`)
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
		srv := serverRefusingSessions4680(t, "CreateUserApiKey", "x", `{}`)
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
