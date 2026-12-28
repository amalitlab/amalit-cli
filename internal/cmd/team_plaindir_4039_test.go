package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#4039: a rename (cli#3920) leaves the old worker name in a session
// binding, and the worker keeps its id and slug (cor:agt:020:02). In a plain
// directory, `start --as <new name>` is the same worker's start, so the
// decision is the resolved worker id, never the cached name.

const liveness4039 = `{"data":{"session":{"id":"s-old","startedAt":"2026-08-11T10:00:00Z","endedAt":%s,"isLive":%s}}}`

// boundState4039 is what the server says of the cached session.
type boundState4039 int

const (
	ended4039 boundState4039 = iota
	live4039
	lapsed4039 // open, and no longer live
)

// renamed4039 caches a binding under the worker's old name, Iris, and answers
// every worker read with the same worker (wkr1) named Nova.
func renamed4039(t *testing.T, state boundState4039) (string, map[string]string) {
	t.Helper()
	dir := plainDir1391(t)
	if err := os.MkdirAll(filepath.Join(dir, plainCache1391), 0o700); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(dir, plainCache1391, team.BindingFileName)
	if err := os.WriteFile(cache, []byte(strings.Replace(bindingWithTeamFixture, `"sessionId":"s-new"`, `"sessionId":"s-old"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	nova := strings.Replace(withLiveness(irisWorkerJSON, "false"), `"name":"Iris","displayName":"Iris"`, `"name":"Nova","displayName":"Nova"`, 1)
	stubs := startStubs1391()
	stubs["GetWorker"] = `{"data":{"worker":` + nova + `}}`
	stubs["GetWorkerInApp"] = stubs["GetWorker"]
	stubs["Workers"] = `{"data":{"workers":{"total":1,"items":[` + nova + `]}}}`
	stubs["WorkersRoster"] = stubs["Workers"]
	stubs["StartTeamSession"] = `{"data":{"startSession":` + strings.Replace(startedSessionJSON, `"name":"Iris","displayName":"Iris"`, `"name":"Nova","displayName":"Nova"`, 1) + `}}`
	stubs["EndTeamSession"] = `{"data":{"endSession":` + endedSessionJSON + `}}`
	ended, isLive := `"2026-08-11T11:00:00Z"`, "false"
	switch state {
	case live4039:
		ended, isLive = "null", "true"
	case lapsed4039:
		ended = "null"
	}
	stubs["GetBoundSessionLiveness"] = strings.Replace(strings.Replace(liveness4039, "%s", ended, 1), "%s", isLive, 1)
	return dir, stubs
}

func TestPlainDir4039RenamedWorkerStartsUnderItsNewName(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state boundState4039
		force bool
		// lapsed: the post-bind note names the replaced session.
		lapsed bool
	}{
		{name: "force over a live session", state: live4039, force: true},
		{name: "ended session without force", state: ended4039},
		{name: "lapsed session without force", state: lapsed4039, lapsed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, stubs := renamed4039(t, tc.state)
			gql, captured := captureGraphQL(t, stubs)
			f, out := testFactory(t)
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
			if tc.force {
				var vars struct {
					ID string `json:"id"`
				}
				if err := json.Unmarshal(captured["EndTeamSession"], &vars); err != nil {
					t.Fatal(err)
				}
				if vars.ID != "s-old" {
					t.Errorf("--force must end the cached session s-old, ended %q", vars.ID)
				}
			}
			note := f.IOStreams.ErrOut.(*strings.Builder).String()
			if got := strings.Contains(note, "replaced lapsed local binding for session s-old"); got != tc.lapsed {
				t.Errorf("lapsed-binding note printed = %v, want %v: %q", got, tc.lapsed, note)
			}
			if !strings.Contains(out.String(), "started session s-new as Nova") {
				t.Errorf("the bind must be reported under the new name, got: %q", out.String())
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
	dir, stubs := renamed4039(t, live4039)
	cache := filepath.Join(dir, plainCache1391, team.BindingFileName)
	before, err := os.ReadFile(cache)
	if err != nil {
		t.Fatal(err)
	}
	gql, captured := captureGraphQL(t, stubs)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start", "--as", "Nova", "--server", gql.URL})
	err = root.Execute()
	if code := exitCodeFor(err); code != exitcode.Conflict {
		t.Fatalf("exit %d, want Conflict: %v", code, err)
	}
	if !strings.Contains(err.Error(), "already bound to worker Iris, now named Nova (session s-old") || strings.Contains(err.Error(), "one worker") {
		t.Errorf("want the existing-binding refusal, got: %v", err)
	}
	for _, op := range []string{"StartTeamSession", "EndTeamSession"} {
		if _, called := captured[op]; called {
			t.Errorf("%s must not be sent", op)
		}
	}
	if raw, err := os.ReadFile(cache); err != nil || string(raw) != string(before) {
		t.Errorf("the binding must be left byte-identical (read error: %v)", err)
	}
}

// The refusal adds the current name only when it differs from the cached one,
// and also says it when liveness cannot be checked.
func TestPlainDir4039AlreadyBoundNames(t *testing.T) {
	for _, tc := range []struct {
		name, as, want  string
		unknownLiveness bool // the refusal must say liveness was not checked
	}{
		{name: "unchanged name", as: "Iris", want: "already bound to worker Iris (session s-old"},
		{name: "renamed, liveness unknown", as: "Nova", want: "already bound to worker Iris, now named Nova (session s-old", unknownLiveness: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, stubs := renamed4039(t, live4039)
			if tc.as == "Iris" {
				stubs = startStubs1391()
				stubs["GetWorkerInApp"] = stubs["GetWorker"]
				stubs["GetBoundSessionLiveness"] = strings.Replace(strings.Replace(liveness4039, "%s", "null", 1), "%s", "true", 1)
			}
			if tc.unknownLiveness {
				stubs["GetBoundSessionLiveness"] = `{"errors":[{"message":"boom"}]}`
			}
			gql, _ := captureGraphQL(t, stubs)
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs([]string{"team", "session", "start", "--as", tc.as, "--server", gql.URL})
			err := root.Execute()
			if code := exitCodeFor(err); code != exitcode.Conflict {
				t.Fatalf("exit %d, want Conflict: %v", code, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("want %q in: %v", tc.want, err)
			}
			if got := strings.Contains(err.Error(), "could not be checked"); got != tc.unknownLiveness {
				t.Errorf("unchecked-liveness refusal = %v, want %v: %v", got, tc.unknownLiveness, err)
			}
		})
	}
}

// A cache with no worker id cannot prove that the named worker is the bound
// one, so --force does not open it either (cli#1391).
func TestPlainDir4039CacheWithoutWorkerIDIsRefused(t *testing.T) {
	for _, force := range []bool{false, true} {
		name := "plain"
		if force {
			name = "force"
		}
		t.Run(name, func(t *testing.T) {
			dir, stubs := renamed4039(t, ended4039)
			cache := filepath.Join(dir, plainCache1391, team.BindingFileName)
			raw, err := os.ReadFile(cache)
			if err != nil {
				t.Fatal(err)
			}
			before := strings.Replace(string(raw), `"workerId":"wkr1",`, "", 1)
			if before == string(raw) {
				t.Fatal("the fixture no longer carries the worker id this case removes")
			}
			if err := os.WriteFile(cache, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			gql, captured := captureGraphQL(t, stubs)
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			args := []string{"team", "session", "start", "--as", "Nova", "--server", gql.URL}
			if force {
				args = append(args, "--force")
			}
			root.SetArgs(args)
			err = root.Execute()
			if code := exitCodeFor(err); code != exitcode.Conflict {
				t.Fatalf("exit %d, want Conflict: %v", code, err)
			}
			for _, want := range []string{"this directory already holds worker Iris's session binding", "session s-old", "a plain directory binds one worker"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("want the directory-held refusal with %q, got: %v", want, err)
				}
			}
			for _, op := range []string{"StartTeamSession", "EndTeamSession"} {
				if _, called := captured[op]; called {
					t.Errorf("%s must not be sent", op)
				}
			}
			if after, err := os.ReadFile(cache); err != nil || string(after) != before {
				t.Errorf("the binding must be left byte-identical (read error: %v)", err)
			}
		})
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
			dir, stubs := renamed4039(t, live4039)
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
