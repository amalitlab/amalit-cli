package cmd

import (
	"os"

	"fmt"
	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// hadron-cli#3921, local seat F1. The server withholds organizationMemberships from a request that carries a worker
// session or a run (hadron-server organizationMemberships840.test.ts), and then `me.id` is still the person's, so the
// command could not tell a hidden list from an empty one. It never meets that case: a read sends the person's token and
// NO worker-session header; only a call whose context carries a session (an opted-in write, the team commands) sends
// one (api.bearerDoer). This pins that from a worktree that IS bound to a worker session, so a later change that routes
// `user get` through the session turns it red and has to rule on the visibility rule first.
func TestUserGetFromABoundWorktreeSendsNoWorkerSession3921(t *testing.T) {
	teamGitDir(t)
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"capabilities":[]}`)
			return
		}
		body := make([]byte, 4096)
		n, _ := r.Body.Read(body)
		mu.Lock()
		seen = append(seen, fmt.Sprintf("session=%q auth=%t", r.Header.Get("X-Hadron-Session"), r.Header.Get("Authorization") != ""))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(body[:n]), "UserOrganizationMemberships") {
			fmt.Fprint(w, membershipsAnswer3921(acmeBeta3921, `{"id":"usr1","roles":["CONTRIBUTOR"]}`, false))
			return
		}
		fmt.Fprint(w, `{"data":{"user":`+adaUser3921+`}}`)
	}))
	defer srv.Close()
	writeTeamBindingIn(t, os.Getenv(team.GitDirEnv), srv.URL)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"user", "get", "ada", "--server", srv.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) < 2 {
		t.Fatalf("expected the ref resolution and the memberships read, saw %v", seen)
	}
	for _, s := range seen {
		if !strings.Contains(s, `session=""`) || !strings.Contains(s, "auth=true") {
			t.Errorf("a read must carry the person's token and no worker session: %s", s)
		}
	}
	if !strings.Contains(out.String(), "Acme") {
		t.Errorf("the person's own list is shown from a worker's worktree:\n%s", out.String())
	}
}
