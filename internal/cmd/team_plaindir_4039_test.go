package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmd/team"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// hadron-cli#4039: a rename (cli#3920) leaves the old worker name in a session
// binding, and the worker keeps its id and slug (cor:agt:020:02). In a plain
// directory, `start --as <new name>` is the same worker's start, so the
// decision is the resolved worker id, never the cached name.

const liveness4039 = `{"data":{"session":{"id":"s-old","startedAt":"2026-08-11T10:00:00Z","endedAt":%s,"isLive":%s}}}`

// renamed4039 caches a binding under the worker's old name, Iris, and answers
// every worker read with the same worker (wkr1) named Nova.
func renamed4039(t *testing.T, live bool) (string, map[string]string) {
	t.Helper()
	dir := plainDir1391(t)
	if err := os.MkdirAll(filepath.Join(dir, plainCache1391), 0o700); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(dir, plainCache1391, team.BindingFileName)
	if err := os.WriteFile(cache, []byte(strings.Replace(bindingWithTeamFixture, `"sessionId":"s-new"`, `"sessionId":"s-old"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	nova := strings.Replace(withLiveness(irisWorkerJSON, "false"), `"name":"Iris"`, `"name":"Nova"`, 1)
	stubs := startStubs1391()
	stubs["GetWorker"] = `{"data":{"worker":` + nova + `}}`
	stubs["GetWorkerInApp"] = stubs["GetWorker"]
	stubs["Workers"] = `{"data":{"workers":{"total":1,"items":[` + nova + `]}}}`
	stubs["WorkersRoster"] = stubs["Workers"]
	stubs["StartTeamSession"] = `{"data":{"startSession":` + strings.Replace(startedSessionJSON, `"name":"Iris"`, `"name":"Nova"`, 1) + `}}`
	stubs["EndTeamSession"] = `{"data":{"endSession":` + endedSessionJSON + `}}`
	ended, isLive := `"2026-08-11T11:00:00Z"`, "false"
	if live {
		ended, isLive = "null", "true"
	}
	stubs["GetBoundSessionLiveness"] = strings.Replace(strings.Replace(liveness4039, "%s", ended, 1), "%s", isLive, 1)
	return dir, stubs
}

func TestPlainDir4039RenamedWorkerStartsUnderItsNewName(t *testing.T) {
	for _, tc := range []struct {
		name        string
		live, force bool
	}{
		{name: "force over a live session", live: true, force: true},
		{name: "ended session without force", live: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, stubs := renamed4039(t, tc.live)
			gql, captured := captureGraphQL(t, stubs)
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			args := []string{"team", "session", "start", "--as", "Nova", "--server", gql.URL}
			if tc.force {
				args = append(args, "--force")
			}
			root.SetArgs(args)
			if err := root.Execute(); err != nil {
				t.Fatalf("the renamed worker must start under its new name: %v", err)
			}
			if _, called := captured["StartTeamSession"]; !called {
				t.Error("StartTeamSession must be sent")
			}
			if _, called := captured["EndTeamSession"]; called != tc.force {
				t.Errorf("EndTeamSession sent = %v, want %v", called, tc.force)
			}
			b := readPlainBinding1391(t, dir)
			if b["sessionId"] != "s-new" || b["workerName"] != "Nova" {
				t.Errorf("the binding must name the new session and the new name, got %v / %v", b["sessionId"], b["workerName"])
			}
		})
	}
}

// Without --force over a live session, the new name gets the answer the old
// name gets: "already bound", not the directory-held refusal.
func TestPlainDir4039RenamedWorkerOverALiveSessionIsAlreadyBound(t *testing.T) {
	_, stubs := renamed4039(t, true)
	gql, captured := captureGraphQL(t, stubs)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start", "--as", "Nova", "--server", gql.URL})
	err := root.Execute()
	if code := exitCodeFor(err); code != exitcode.Conflict {
		t.Fatalf("exit %d, want Conflict: %v", code, err)
	}
	if !strings.Contains(err.Error(), "already bound to worker Iris") || strings.Contains(err.Error(), "one worker") {
		t.Errorf("want the existing-binding refusal, got: %v", err)
	}
	for _, op := range []string{"StartTeamSession", "EndTeamSession"} {
		if _, called := captured[op]; called {
			t.Errorf("%s must not be sent", op)
		}
	}
}

// cor:agt:020:08: a name the server does not resolve gets the server's own
// not-found answer, never the directory-held refusal, and writes nothing.
func TestPlainDir4039UnknownNameIsNotFound(t *testing.T) {
	for _, force := range []bool{false, true} {
		name := "plain"
		if force {
			name = "force"
		}
		t.Run(name, func(t *testing.T) {
			dir, stubs := renamed4039(t, true)
			stubs["GetWorkerInApp"] = `{"errors":[{"message":"Worker not found","extensions":{"code":"WORKER_NOT_FOUND"}}]}`
			stubs["GetWorker"] = stubs["GetWorkerInApp"]
			cache := filepath.Join(dir, plainCache1391, team.BindingFileName)
			before, _ := os.ReadFile(cache)
			gql, captured := captureGraphQL(t, stubs)
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			args := []string{"team", "session", "start", "--as", "Nobody", "--server", gql.URL}
			if force {
				args = append(args, "--force")
			}
			root.SetArgs(args)
			err := root.Execute()
			if code := exitCodeFor(err); code != exitcode.NotFound {
				t.Fatalf("exit %d, want NotFound: %v", code, err)
			}
			for _, op := range []string{"StartTeamSession", "EndTeamSession"} {
				if _, called := captured[op]; called {
					t.Errorf("%s must not be sent", op)
				}
			}
			if raw, _ := os.ReadFile(cache); string(raw) != string(before) {
				t.Error("the binding must be left byte-identical")
			}
		})
	}
}
