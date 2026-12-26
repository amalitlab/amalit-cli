package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#4475, the CLI half of amalit-server#8433 (cor:agt:020:03): a resume of a LIVE session that another host
// last drove is refused SESSION_DRIVEN_ELSEWHERE, and `session start --force` (no worker named) is the informed
// takeover: the first request never carries `force`, the refusal's drivenFrom and lastSeenAt are shown, then ONE retry
// carries `force: true`.

const drivenElsewhere4475 = `{"errors":[{"message":"live elsewhere","extensions":{"code":"SESSION_DRIVEN_ELSEWHERE",` +
	`"drivenFrom":"host-a","lastSeenAt":"2026-12-25T07:00:00.000Z"}}],"data":null}`

// resumeRun4475 runs `team session start <args>` against a server whose ResumeTeamSession answers come from answers,
// in order (the last one repeats). It returns the error, the variables of every ResumeTeamSession request, every
// other operation seen, and stderr.
func resumeRun4475(t *testing.T, answers []string, args ...string) (inputs []map[string]any, other map[string]int, stderr string, err error) {
	t.Helper()
	teamGitDir(t)
	t.Setenv("AMALIT_LAUNCH_GRANT", "")
	other = map[string]int{}
	stubs := resumeStubs("RESUMED")
	var gqlVars map[string]json.RawMessage
	calls := 0
	srv, captured := captureGraphQLFunc(t, func(op string) string {
		if op == "ResumeTeamSession" {
			inputs = append(inputs, resumeInput(t, gqlVars[op]))
			i := calls
			if i >= len(answers) {
				i = len(answers) - 1
			}
			calls++
			return answers[i]
		}
		other[op]++
		return stubs[op]
	})
	gqlVars = captured
	f, _ := testFactory(t)
	var errBuf strings.Builder
	f.IOStreams.ErrOut = &errBuf
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"team", "session", "start", "--server", srv.URL}, args...))
	err = root.Execute()
	return inputs, other, errBuf.String(), err
}

func TestResumeForceIsInformedAndRetriesOnce4475(t *testing.T) {
	inputs, other, stderr, err := resumeRun4475(t, []string{drivenElsewhere4475, resumeStubs("RESUMED")["ResumeTeamSession"]}, "--force")
	if err != nil {
		t.Fatalf("a forced resume must succeed after the refusal: %v", err)
	}
	if len(inputs) != 2 {
		t.Fatalf("want a first request and ONE retry, got %d requests", len(inputs))
	}
	if _, has := inputs[0]["force"]; has {
		t.Errorf("the first request must carry no force, got %v", inputs[0]["force"])
	}
	if inputs[1]["force"] != true {
		t.Errorf("the retry must carry force: true, got %v", inputs[1]["force"])
	}
	for _, want := range []string{"host-a", "2026-12-25T07:00:00.000Z"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the takeover must show %q on stderr: %q", want, stderr)
		}
	}
	if other["StartTeamSession"] != 0 || other["EndTeamSession"] != 0 {
		t.Errorf("--force on a resume starts and ends nothing: %v", other)
	}
}

// With no refusal there is nothing to override: force is never sent.
func TestResumeForceNotSentWhenNotRefused4475(t *testing.T) {
	inputs, _, stderr, err := resumeRun4475(t, []string{resumeStubs("RESUMED")["ResumeTeamSession"]}, "--force")
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1 {
		t.Fatalf("one request, got %d", len(inputs))
	}
	if _, has := inputs[0]["force"]; has {
		t.Errorf("force must not be sent to a server that did not refuse: %v", inputs[0])
	}
	if strings.Contains(stderr, "host-a") {
		t.Errorf("nothing was displaced, so nothing is shown: %q", stderr)
	}
}

// Without --force the request is the ordinary one, and the refusal shows both facts, names --force and exits 5.
func TestResumeWithoutForceRefusesWithTheDriverAndExit5_4475(t *testing.T) {
	inputs, _, _, err := resumeRun4475(t, []string{drivenElsewhere4475})
	if code := exitCodeFor(err); code != exitcode.Conflict {
		t.Fatalf("exit = %d, want %d (Conflict); err: %v", code, exitcode.Conflict, err)
	}
	for _, want := range []string{"host-a", "2026-12-25T07:00:00.000Z", "--force", "no claim was spent"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal must say %q: %v", want, err)
		}
	}
	if len(inputs) != 1 {
		t.Fatalf("no --force: exactly one request, got %d", len(inputs))
	}
	if _, has := inputs[0]["force"]; has {
		t.Errorf("the ordinary request carries no force: %v", inputs[0])
	}
}

// A second refusal after the forced retry is the answer: no third request.
func TestResumeForceDoesNotLoop4475(t *testing.T) {
	inputs, _, _, err := resumeRun4475(t, []string{drivenElsewhere4475}, "--force")
	if err == nil {
		t.Fatal("a refusal that persists after force must be an error")
	}
	if len(inputs) != 2 {
		t.Errorf("one retry at most, got %d requests", len(inputs))
	}
	if code := exitCodeFor(err); code != exitcode.Conflict {
		t.Errorf("exit = %d, want %d", code, exitcode.Conflict)
	}
}

// The driver's host is self-reported text: control characters never reach the terminal.
func TestResumeForceShowsTheDriverSafely4475(t *testing.T) {
	forged := strings.Replace(drivenElsewhere4475, `host-a`, `host-a\u001b[2J\nforged: line`, 1)
	_, _, stderr, _ := resumeRun4475(t, []string{forged, resumeStubs("RESUMED")["ResumeTeamSession"]}, "--force")
	if strings.ContainsAny(stderr, "\x1b") || strings.Contains(stderr, "\nforged: line") {
		t.Errorf("drivenFrom must go through SafeLine: %q", stderr)
	}
	if !strings.Contains(stderr, "host-a") {
		t.Errorf("the driver is still shown: %q", stderr)
	}
}

// After a forced retry that resumed the session tookOver is known: true. (It stays null when nothing was displaced:
// TestTookOverIsNullWhenNothingWasDisplaced4504.)
func TestResumeForceReportsTookOver4475(t *testing.T) {
	if got := readTookOver4475(t, []string{drivenElsewhere4475, resumeStubs("RESUMED")["ResumeTeamSession"]}, "--force"); got != true {
		t.Errorf("tookOver after a forced retry = %v, want true", got)
	}
}

// The session ended between the refusal and the forced retry, so the retry STARTED a new session: nobody was
// displaced, and tookOver reads false, never true.
func TestResumeForceRetryThatStartsANewSessionDisplacedNobody4475(t *testing.T) {
	if got := readTookOver4475(t, []string{drivenElsewhere4475, resumeStubs("STARTED")["ResumeTeamSession"]}, "--force"); got != false {
		t.Errorf("tookOver after a forced retry that STARTED a session = %v, want false", got)
	}
}

// readTookOver4475 runs `team session start --json <args>` against a server that answers the ResumeTeamSession
// requests with answers in order (the last repeats), and returns the `tookOver` field of the JSON result.
func readTookOver4475(t *testing.T, answers []string, args ...string) any {
	t.Helper()
	got, _ := readTookOverCounting4508(t, answers, args...)
	return got
}

// readTookOverCounting4508 is readTookOver4475 that also returns how many ResumeTeamSession requests were sent.
func readTookOverCounting4508(t *testing.T, answers []string, args ...string) (tookOver any, requests int) {
	t.Helper()
	teamGitDir(t)
	t.Setenv("AMALIT_LAUNCH_GRANT", "")
	stubs := resumeStubs("RESUMED")
	n := 0
	srv, _ := captureGraphQLFunc(t, func(op string) string {
		if op == "ResumeTeamSession" {
			a := answers[min(n, len(answers)-1)]
			n++
			return a
		}
		return stubs[op]
	})
	f, out := testFactory(t)
	f.JSON = true
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"team", "session", "start", "--json", "--server", srv.URL}, args...))
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(out.String()), &res); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	return res["tookOver"], n
}

// The --json refusal keeps the server code and says what the server said.
func TestResumeDrivenElsewhereJSONEnvelope4475(t *testing.T) {
	teamGitDir(t)
	t.Setenv("AMALIT_LAUNCH_GRANT", "")
	gql, _ := captureGraphQL(t, map[string]string{"ResumeTeamSession": drivenElsewhere4475})
	f, out := testFactory(t)
	f.JSON = true
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start", "--json", "--server", gql.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("want a refusal")
	}
	renderError(f, err)
	var env struct {
		Error struct {
			ServerCode string         `json:"serverCode"`
			Extensions map[string]any `json:"extensions"`
		} `json:"error"`
	}
	if jerr := json.Unmarshal([]byte(out.String()), &env); jerr != nil {
		t.Fatalf("envelope: %v", jerr)
	}
	if env.Error.ServerCode != "SESSION_DRIVEN_ELSEWHERE" || env.Error.Extensions["drivenFrom"] != "host-a" || env.Error.Extensions["lastSeenAt"] != "2026-12-25T07:00:00.000Z" {
		t.Errorf("envelope = %+v", env)
	}
}

// --force on a resume overrides the host guard and nothing else: a worktree still bound to a live session refuses
// before any request, and another worker's waiting item (WORKER_MISMATCH) is still refused, with no retry.
func TestResumeForceLeavesTheOtherRefusalsAlone4475(t *testing.T) {
	t.Run("live binding", func(t *testing.T) {
		dir := teamGitDir(t)
		t.Setenv("AMALIT_LAUNCH_GRANT", "")
		path := filepath.Join(dir, "hadron-team-session.json")
		if err := os.WriteFile(path, []byte(bindingFixture), 0o600); err != nil {
			t.Fatal(err)
		}
		stubs := resumeStubs("RESUMED")
		stubs["GetBoundSessionLiveness"] = `{"data":{"session":{"id":"s-new","startedAt":"2026-08-11T10:00:00Z","endedAt":null,"isLive":true}}}`
		gql, captured := captureGraphQL(t, stubs)
		f, _ := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"team", "session", "start", "--server", gql.URL, "--force"})
		err := root.Execute()
		if code := exitCodeFor(err); code != exitcode.Conflict {
			t.Fatalf("exit = %d, want %d; err: %v", code, exitcode.Conflict, err)
		}
		if _, called := captured["ResumeTeamSession"]; called {
			t.Error("a live binding refuses before any request, force or not")
		}
		if _, called := captured["EndTeamSession"]; called {
			t.Error("--force on a resume ends nothing")
		}
		if data, _ := os.ReadFile(path); string(data) != bindingFixture {
			t.Errorf("the binding must stay: %s", data)
		}
	})
	t.Run("worker mismatch", func(t *testing.T) {
		dir := teamGitDir(t)
		t.Setenv("AMALIT_LAUNCH_GRANT", "")
		writeBinding(t, dir)
		var inputs int
		srv, _ := captureGraphQLFunc(t, func(op string) string {
			switch op {
			case "ResumeTeamSession":
				inputs++
				return mismatchStubs("CLAIM")[op]
			case "GetBoundSessionLiveness":
				return mismatchStubs("CLAIM")[op]
			}
			return ""
		})
		f, _ := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"team", "session", "start", "--server", srv.URL, "--force"})
		err := root.Execute()
		if code := exitCodeFor(err); code != exitcode.Conflict || err == nil || !strings.Contains(err.Error(), "Greer") {
			t.Fatalf("the mismatch refusal stands: exit %d, %v", code, err)
		}
		if inputs != 1 {
			t.Errorf("a mismatch is not retried with force: %d requests", inputs)
		}
	})
}

// A live session moved between two hosts (`team host move`): the moved agent has no binding and was launched for the
// worker, so its resume names that worker, is refused as driven from the source host, and a forced retry binds it.
func TestMovedAgentResumesALiveSessionWithForce4475(t *testing.T) {
	teamGitDir(t)
	t.Setenv("AMALIT_LAUNCH_GRANT", "")
	answers := []string{drivenElsewhere4475, resumeStubs("RESUMED")["ResumeTeamSession"]}
	var inputs []map[string]any
	var vars map[string]json.RawMessage
	srv, captured := captureGraphQLFunc(t, func(op string) string {
		if op == "ResumeTeamSession" {
			inputs = append(inputs, resumeInput(t, vars[op]))
			return answers[min(len(inputs)-1, len(answers)-1)]
		}
		return resumeStubs("RESUMED")[op]
	})
	vars = captured
	t.Setenv("AMALIT_LAUNCHED_WORKER", "wkr1")
	t.Setenv("AMALIT_LAUNCHED_SERVER", srv.URL)
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start", "--server", srv.URL, "--force"})
	if err := root.Execute(); err != nil {
		t.Fatalf("the moved agent must resume: %v", err)
	}
	if len(inputs) != 2 || inputs[0]["expectedWorkerRef"] != "wkr1" || inputs[1]["expectedWorkerRef"] != "wkr1" {
		t.Fatalf("both requests name the launched worker: %v", inputs)
	}
	if _, has := inputs[0]["force"]; has || inputs[1]["force"] != true {
		t.Errorf("force only on the retry: %v", inputs)
	}
}
