package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
)

// cli#4310: the `task create --dry-run` preview predicts a create, so it carries the
// worker session that create would. No other read starts carrying it.

const preview4310 = `{"data":{"previewAgentTaskMatch":{"takenAt":"2026-12-21T12:00:00Z","refusal":null,"items":[
 {"position":1,"named":false,"failureReason":"NOBODY_FREE","pick":null,"candidates":[]}]}}}`

func run4310(t *testing.T, bound bool, argv ...string) (*[]attnCall, string) {
	t.Helper()
	responses := batchResponses1565(1, "")
	responses["AgentTaskMatchPreview"] = preview4310
	if bound {
		writeTeamBinding(t)
	} else {
		t.Setenv(team.GitDirEnv, t.TempDir())
	}
	srv, calls := attnServer(t, responses)
	if bound {
		setTeamBindingServer(t, srv.URL)
	}
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL, "team", "task", "create"}, argv...))
	if err := root.Execute(); err != nil {
		t.Fatalf("%v: %v", argv, err)
	}
	return calls, f.IOStreams.ErrOut.(*strings.Builder).String()
}

func TestTaskCreateDryRunSendsTheCreatesSession4310(t *testing.T) {
	batch := writeBatch1565(t, `[{"task":{"title":"a"}}]`)
	for name, argv := range map[string][]string{"single": {"x"}, "batch": {"--batch-file", batch}} {
		t.Run(name, func(t *testing.T) {
			create := map[string]string{"single": "AgentTaskCreate", "batch": "AgentTaskCreateBatch"}[name]
			real, _ := run4310(t, true, argv...)
			want := c2Mutation(t, real, create).Session
			calls, _ := run4310(t, true, append([]string{"--dry-run"}, argv...)...)
			if got := c2Mutation(t, calls, "AgentTaskMatchPreview").Session; want == "" || got != want {
				t.Fatalf("preview session = %q, create session = %q", got, want)
			}
			for _, c := range *calls {
				if c.Op != "AgentTaskMatchPreview" && c.Session != "" {
					t.Errorf("%s must not carry the session", c.Op)
				}
			}
		})
	}
}

// Without a binding the preview goes as the person, and says so without calling it a write.
func TestTaskCreateDryRunWithoutABindingSendsNoSession4310(t *testing.T) {
	calls, errOut := run4310(t, false, "x", "--app", "acme.com:eng-team", "--dry-run")
	if got := c2Mutation(t, calls, "AgentTaskMatchPreview").Session; got != "" {
		t.Fatalf("session = %q", got)
	}
	if strings.Contains(errOut, "team write") {
		t.Errorf("a dry run is not a write: %q", errOut)
	}
}

// A binding for another server, or an --app naming another App, attaches nothing:
// the create would not carry the session there either.
func TestTaskCreateDryRunOtherServerOrAppSendsNoSession4310(t *testing.T) {
	for name, tc := range map[string]struct {
		server string
		argv   []string
	}{
		"other server": {server: "https://other.example", argv: []string{"--app", "capp100000000000000000000"}},
		"other app":    {argv: []string{"--app", "capp200000000000000000000"}},
	} {
		t.Run(name, func(t *testing.T) {
			writeTeamBinding(t)
			srv, calls := attnServer(t, map[string]string{"AgentTaskMatchPreview": preview4310,
				"TeamAppIdentity": `{"data":{"app":{"id":"capp200000000000000000000","urn":"hrn:app:acme.com:other","name":"Other"}}}`})
			bound := tc.server
			if bound == "" {
				bound = srv.URL
			}
			setTeamBindingServer(t, bound)
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append([]string{"--server", srv.URL, "team", "task", "create", "x", "--dry-run"}, tc.argv...))
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			if got := c2Mutation(t, calls, "AgentTaskMatchPreview").Session; got != "" {
				t.Fatalf("session = %q", got)
			}
		})
	}
}
