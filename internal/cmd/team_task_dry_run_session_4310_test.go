package cmd

import (
	"os"
	"path/filepath"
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
		noWorktreeCwd(t)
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
	errOut, ok := f.IOStreams.ErrOut.(*strings.Builder)
	if !ok {
		t.Fatalf("ErrOut is %T, not a *strings.Builder", f.IOStreams.ErrOut)
	}
	return calls, errOut.String()
}

func TestTaskCreateDryRunSendsTheCreatesSession4310(t *testing.T) {
	batch := writeBatch1565(t, `[{"task":{"title":"a"}}]`)
	for name, tc := range map[string]struct {
		argv     []string
		createOp string
	}{
		"single": {[]string{"x"}, "AgentTaskCreate"},
		"batch":  {[]string{"--batch-file", batch}, "AgentTaskCreateBatch"},
	} {
		t.Run(name, func(t *testing.T) {
			created, _ := run4310(t, true, tc.argv...)
			want := c2Mutation(t, created, tc.createOp).Session
			calls, _ := run4310(t, true, append([]string{"--dry-run"}, tc.argv...)...)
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
	t.Run("not in a worktree", func(t *testing.T) {
		calls, errOut := run4310(t, false, "x", "--app", "acme.com:eng-team", "--dry-run")
		if got := c2Mutation(t, calls, "AgentTaskMatchPreview").Session; got != "" {
			t.Fatalf("session = %q", got)
		}
		if strings.Contains(errOut, "team write") {
			t.Errorf("a dry run is not a write: %q", errOut)
		}
		wantOneNoWorktreeNote(t, errOut)
		if !strings.Contains(errOut, "this team dry run is being sent as you") {
			t.Errorf("the no-worktree note must name the dry run: %q", errOut)
		}
	})
	// A worktree whose git dir holds no binding file: silent, and still no session.
	t.Run("a worktree with no binding", func(t *testing.T) {
		t.Setenv(team.GitDirEnv, t.TempDir())
		responses := batchResponses1565(1, "")
		responses["AgentTaskMatchPreview"] = preview4310
		srv, calls := attnServer(t, responses)
		f, _ := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"--server", srv.URL, "team", "task", "create", "x", "--app", "acme.com:eng-team", "--dry-run"})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		if got := c2Mutation(t, calls, "AgentTaskMatchPreview").Session; got != "" {
			t.Fatalf("session = %q", got)
		}
	})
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

const bindingFile4317 = "hadron-team-session.json"

// dryRunWithBindingChange4317 runs `task create --dry-run --app <the bound App>` with
// the binding file changed when the App lookup arrives, between the guard's first
// read of the binding and the preview (cli#4317). It returns the preview's call and
// the command's stderr.
func dryRunWithBindingChange4317(t *testing.T, change func(old string) string) (attnCall, string) {
	t.Helper()
	writeTeamBinding(t)
	path := filepath.Join(os.Getenv(team.GitDirEnv), bindingFile4317)
	responses := batchResponses1565(1, "")
	responses["AgentTaskMatchPreview"] = preview4310
	responses["TeamAppIdentity"] = teamAppIdentityJSON
	srv, calls := attnServerHook(t, responses, func(op string) {
		if op != "TeamAppIdentity" {
			return
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(path, []byte(change(string(b))), 0o600); err != nil {
			t.Error(err)
		}
	})
	setTeamBindingServer(t, srv.URL)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "team", "task", "create", "x", "--app", "hrn:app:acme.com:eng-team", "--dry-run"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	errOut, ok := f.IOStreams.ErrOut.(*strings.Builder)
	if !ok {
		t.Fatalf("ErrOut is %T, not a *strings.Builder", f.IOStreams.ErrOut)
	}
	return c2Mutation(t, calls, "AgentTaskMatchPreview"), errOut.String()
}

// A binding rebound to another session while the App is looked up attaches nothing.
func TestTaskCreateDryRunReboundBindingSendsNoSession4317(t *testing.T) {
	call, _ := dryRunWithBindingChange4317(t, func(old string) string {
		return strings.ReplaceAll(old, "s-new", "replacement")
	})
	if call.Session != "" {
		t.Fatalf("session = %q after a rebind", call.Session)
	}
}

// A binding that becomes unreadable between the reads attaches nothing and says so,
// naming the dry run.
func TestTaskCreateDryRunBindingUnreadableMidwaySendsNoSession4317(t *testing.T) {
	call, errOut := dryRunWithBindingChange4317(t, func(string) string { return "{not json" })
	if call.Session != "" {
		t.Fatalf("session = %q", call.Session)
	}
	if !strings.Contains(errOut, "this dry run carries no worktree session") {
		t.Errorf("the note must name the dry run: %q", errOut)
	}
}

// A binding that is unreadable from the start does the same.
func TestTaskCreateDryRunUnreadableBindingSendsNoSession4317(t *testing.T) {
	writeTeamBinding(t)
	path := filepath.Join(os.Getenv(team.GitDirEnv), bindingFile4317)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	responses := batchResponses1565(1, "")
	responses["AgentTaskMatchPreview"] = preview4310
	srv, calls := attnServer(t, responses)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"--server", srv.URL, "team", "task", "create", "x", "--app", "acme.com:eng-team", "--dry-run"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := c2Mutation(t, calls, "AgentTaskMatchPreview").Session; got != "" {
		t.Fatalf("session = %q", got)
	}
	errOut, ok := f.IOStreams.ErrOut.(*strings.Builder)
	if !ok {
		t.Fatalf("ErrOut is %T", f.IOStreams.ErrOut)
	}
	if !strings.Contains(errOut.String(), "this dry run carries no worktree session") {
		t.Errorf("the note must name the dry run: %q", errOut.String())
	}
}
