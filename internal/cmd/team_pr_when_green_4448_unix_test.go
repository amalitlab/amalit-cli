//go:build unix

package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4448: `coding pr freeze <build task> --when-green` waits for the PR's checks at its head through the
// user's own `gh`, freezes that head once they pass, and refuses or exits non-zero otherwise. The tests put a
// fake `gh` first on PATH that answers `gh pr view` from numbered files (the last one repeats), and records
// its argv and the environment it was given.

const (
	headA4448 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	headB4448 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	prURL4448 = "https://github.com/acme/app/pull/9"
	task4448  = "hrn:agenttask:us.amalit.ai:team:AT0.7"
)

const fakeGH4448 = `#!/bin/sh
dir="$FAKE_GH_DIR"
n=$(cat "$dir/n" 2>/dev/null || echo 0)
n=$((n+1))
echo "$n" > "$dir/n"
printf '%s\n' "$*" >> "$dir/args.log"
env >> "$dir/env.log"
f="$dir/$n.json"
if [ ! -f "$f" ]; then f=$(ls "$dir"/*.json | sort -V | tail -1); fi
case "$f" in *.err.json) cat "$f" >&2; exit 1;; esac
cat "$f"
`

// ghSnapshot4448 renders one `gh pr view --json headRefOid,state,statusCheckRollup` answer.
func ghSnapshot4448(head, state string, checks ...string) string {
	return fmt.Sprintf(`{"headRefOid":%q,"state":%q,"statusCheckRollup":[%s]}`, head, state, strings.Join(checks, ","))
}

func checkRun4448(name, status, conclusion, started string) string {
	return fmt.Sprintf(`{"__typename":"CheckRun","name":%q,"workflowName":"CI","status":%q,"conclusion":%q,"startedAt":%q,"completedAt":"","detailsUrl":"https://example.test/x"}`, name, status, conclusion, started)
}

func passed4448(name string) string {
	return checkRun4448(name, "COMPLETED", "SUCCESS", "2026-12-24T10:00:00Z")
}

func pending4448(name string) string {
	return checkRun4448(name, "IN_PROGRESS", "", "2026-12-24T10:00:00Z")
}

type ghFake4448 struct{ dir string }

// installGH4448 puts the fake gh first on PATH; snapshots are answered in order and the last repeats. A
// snapshot that starts with "ERR:" is a gh failure (its text on stderr, exit 1).
func installGH4448(t *testing.T, snapshots ...string) ghFake4448 {
	t.Helper()
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGH4448), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, s := range snapshots {
		name := fmt.Sprintf("%d.json", i+1)
		if rest, ok := strings.CutPrefix(s, "ERR:"); ok {
			name, s = fmt.Sprintf("%d.err.json", i+1), rest
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_GH_DIR", dir)
	return ghFake4448{dir: dir}
}

func (g ghFake4448) calls() int {
	b, _ := os.ReadFile(filepath.Join(g.dir, "n"))
	n := 0
	_, _ = fmt.Sscanf(strings.TrimSpace(string(b)), "%d", &n)
	return n
}

func (g ghFake4448) file(name string) string {
	b, _ := os.ReadFile(filepath.Join(g.dir, name))
	return string(b)
}

func refsReply4448(refs ...string) string {
	return `{"data":{"agentTask":{"id":"t1","references":[` + strings.Join(refs, ",") + `]}}}`
}

func prRef4448(target string) string {
	return fmt.Sprintf(`{"kind":"PULL_REQUEST","target":%q,"label":null}`, target)
}

const freezeReply4448 = `{"data":{"freezePullRequestHead":{"task":{"id":"t1","handle":"AT0.7","status":"STARTED"},"action":{"code":"pr.frozen","state":"UNMAPPED","taskLoc":null,"taskUrn":null}}}}`

type run4448 struct {
	out      string
	errOut   string
	err      error
	freezes  int
	sets     int
	freezeV  json.RawMessage
	setV     json.RawMessage
	refReads int
}

func runWhenGreen4448(t *testing.T, refs string, args ...string) run4448 {
	t.Helper()
	srv, count, vars := countingGraphQL(t, map[string]string{
		"PRTaskReferences":    refs,
		"PRTaskSetReferences": `{"data":{"updateAgentTask":{"id":"t1","references":[` + prRef4448(prURL4448) + `]}}}`,
		"PRFreeze":            freezeReply4448,
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"coding", "pr", "freeze", task4448, "--server", srv.URL, "--poll-interval", "5ms"}, args...))
	err := root.Execute()
	if err != nil {
		renderError(f, err)
	}
	return run4448{out: out.String(), errOut: f.IOStreams.ErrOut.(*strings.Builder).String(), err: err,
		freezes: count("PRFreeze"), sets: count("PRTaskSetReferences"), freezeV: vars("PRFreeze"), setV: vars("PRTaskSetReferences"), refReads: count("PRTaskReferences")}
}

func wantExit4448(t *testing.T, r run4448, code int, contains ...string) {
	t.Helper()
	if got := exitCodeFor(r.err); got != code {
		t.Fatalf("exit = %d, want %d (err %v)\nstderr: %s", got, code, r.err, r.errOut)
	}
	for _, c := range contains {
		if !strings.Contains(r.errOut+r.out, c) {
			t.Errorf("output does not name %q:\nstdout: %s\nstderr: %s", c, r.out, r.errOut)
		}
	}
	if r.freezes != 0 {
		t.Errorf("froze %d times on a refusal", r.freezes)
	}
}

// Green at the head: pending first, then every check passes on two reads in a row; the head the PR has is
// frozen, gh is asked exactly for the PR, and gh never sees the amalit credential.
func TestWhenGreenFreezesTheHeadOnceTheChecksPass4448(t *testing.T) {
	gh := installGH4448(t,
		ghSnapshot4448(headA4448, "OPEN", passed4448("build"), pending4448("lint")),
		ghSnapshot4448(headA4448, "OPEN", passed4448("build"), passed4448("lint")),
	)
	r := runWhenGreen4448(t, refsReply4448(prRef4448(prURL4448)), "--when-green", "--json")
	if r.err != nil {
		t.Fatalf("%v\n%s", r.err, r.errOut)
	}
	var v map[string]any
	if json.Unmarshal(r.freezeV, &v) != nil || v["head"] != headA4448 || v["taskRef"] != task4448 {
		t.Fatalf("freeze variables: %s", r.freezeV)
	}
	if r.freezes != 1 || r.sets != 0 {
		t.Fatalf("freezes=%d sets=%d", r.freezes, r.sets)
	}
	if gh.calls() < 3 {
		t.Errorf("froze after %d reads; green must hold on two reads in a row", gh.calls())
	}
	if want := "pr view " + prURL4448 + " --json headRefOid,state,statusCheckRollup"; !strings.Contains(gh.file("args.log"), want) {
		t.Errorf("gh argv:\n%s\nwant %q", gh.file("args.log"), want)
	}
	if env := gh.file("env.log"); strings.Contains(env, "AMALIT_TOKEN") || strings.Contains(env, "hdr_user_test") {
		t.Error("the amalit credential reached gh's environment")
	}
	var dto struct {
		Task      map[string]any `json:"task"`
		WhenGreen struct {
			PR       string `json:"pr"`
			Head     string `json:"head"`
			RefAdded bool   `json:"refAdded"`
			Checks   []struct {
				Name, Workflow, Result string
			} `json:"checks"`
		} `json:"whenGreen"`
	}
	if err := json.Unmarshal([]byte(r.out), &dto); err != nil {
		t.Fatalf("%v: %s", err, r.out)
	}
	if dto.Task["id"] != "t1" || dto.WhenGreen.Head != headA4448 || dto.WhenGreen.PR != prURL4448 || dto.WhenGreen.RefAdded || len(dto.WhenGreen.Checks) != 2 || dto.WhenGreen.Checks[0].Result != "pass" {
		t.Errorf("--json: %s", r.out)
	}
}

// A failed check exits 1 naming it, and nothing is frozen; a failed run that was re-run and passed counts as
// passed (the newest run of a check wins).
func TestWhenGreenFailureExitsNamingTheFailedChecks4448(t *testing.T) {
	installGH4448(t,
		ghSnapshot4448(headA4448, "OPEN", pending4448("build"), pending4448("lint")),
		ghSnapshot4448(headA4448, "OPEN", checkRun4448("build", "COMPLETED", "FAILURE", "2026-12-24T10:00:00Z"), checkRun4448("lint", "COMPLETED", "TIMED_OUT", "2026-12-24T10:00:00Z")),
	)
	r := runWhenGreen4448(t, refsReply4448(prRef4448(prURL4448)), "--when-green")
	wantExit4448(t, r, exitcode.Error, "CI / build", "CI / lint", "not frozen")

	installGH4448(t, ghSnapshot4448(headA4448, "OPEN",
		checkRun4448("build", "COMPLETED", "FAILURE", "2026-12-24T10:00:00Z"),
		checkRun4448("build", "COMPLETED", "SUCCESS", "2026-12-24T11:00:00Z")))
	if r := runWhenGreen4448(t, refsReply4448(prRef4448(prURL4448)), "--when-green"); r.err != nil || r.freezes != 1 {
		t.Errorf("a re-run that passed still blocked the freeze: %v\n%s", r.err, r.errOut)
	}
}

// Still pending at the deadline: exit 6 naming the checks it waited for, nothing frozen. A PR with no checks
// at all is waited for too, never frozen as green.
func TestWhenGreenTimeoutExitsSixNamingThePendingChecks4448(t *testing.T) {
	installGH4448(t, ghSnapshot4448(headA4448, "OPEN", passed4448("build"), pending4448("e2e"), checkRun4448("docs", "COMPLETED", "", "2026-12-24T10:00:00Z")))
	r := runWhenGreen4448(t, refsReply4448(prRef4448(prURL4448)), "--when-green", "--timeout", "60ms")
	// A completed check run with no conclusion yet is still pending, never a pass.
	wantExit4448(t, r, exitcode.Cancelled, "CI / e2e", "CI / docs", "not frozen")

	installGH4448(t, ghSnapshot4448(headA4448, "OPEN"))
	r = runWhenGreen4448(t, refsReply4448(prRef4448(prURL4448)), "--when-green", "--timeout", "60ms")
	wantExit4448(t, r, exitcode.Cancelled, "no checks")
}

// The head moves while waiting: refused (exit 5), naming both heads, nothing frozen.
func TestWhenGreenRefusesWhenTheHeadMoves4448(t *testing.T) {
	installGH4448(t,
		ghSnapshot4448(headA4448, "OPEN", pending4448("build")),
		ghSnapshot4448(headB4448, "OPEN", passed4448("build")),
	)
	r := runWhenGreen4448(t, refsReply4448(prRef4448(prURL4448)), "--when-green")
	wantExit4448(t, r, exitcode.Conflict, headA4448[:12], headB4448[:12])
}

// A head given on the command line must be the PR's head at the start; otherwise refused before any write.
func TestWhenGreenRefusesAGivenHeadThatIsNotThePRHead4448(t *testing.T) {
	installGH4448(t, ghSnapshot4448(headB4448, "OPEN", passed4448("build")))
	r := runWhenGreen4448(t, refsReply4448(), "--when-green", "--pr", prURL4448, headA4448)
	wantExit4448(t, r, exitcode.Conflict, headB4448[:12])
	if r.sets != 0 {
		t.Error("the reference was added before the head was confirmed")
	}
	installGH4448(t, ghSnapshot4448(headA4448, "OPEN", passed4448("build")))
	if r := runWhenGreen4448(t, refsReply4448(prRef4448(prURL4448)), "--when-green", "--head", headA4448); r.err != nil || r.freezes != 1 {
		t.Errorf("the PR's own head given with --head was refused: %v\n%s", r.err, r.errOut)
	}
}

// A closed or merged PR is refused (exit 5).
func TestWhenGreenRefusesAPRThatIsNotOpen4448(t *testing.T) {
	installGH4448(t, ghSnapshot4448(headA4448, "MERGED", passed4448("build")))
	wantExit4448(t, runWhenGreen4448(t, refsReply4448(prRef4448(prURL4448)), "--when-green"), exitcode.Conflict, "MERGED")
	// Refused before the reference write: a closed PR is never added to the task.
	installGH4448(t, ghSnapshot4448(headA4448, "CLOSED", passed4448("build")))
	r := runWhenGreen4448(t, refsReply4448(), "--when-green", "--pr", prURL4448)
	wantExit4448(t, r, exitcode.Conflict, "CLOSED")
	if r.sets != 0 {
		t.Error("the reference of a closed PR was added")
	}
}

// --pr adds the pull-request reference to a build task that has none, keeping its other references in
// order, before the wait; a task with none and no --pr is refused before gh is asked.
func TestWhenGreenAddsThePRReferenceWhenTheTaskHasNone4448(t *testing.T) {
	installGH4448(t, ghSnapshot4448(headA4448, "OPEN", passed4448("build")))
	issue := `{"kind":"ISSUE","target":"https://github.com/acme/app/issues/7","label":"the issue"}`
	r := runWhenGreen4448(t, refsReply4448(issue), "--when-green", "--pr", prURL4448, "--json")
	if r.err != nil || r.sets != 1 || r.freezes != 1 {
		t.Fatalf("err=%v sets=%d freezes=%d\n%s", r.err, r.sets, r.freezes, r.errOut)
	}
	var v struct {
		TaskRef string `json:"taskRef"`
		Input   struct {
			References []map[string]any `json:"references"`
		} `json:"input"`
	}
	if err := json.Unmarshal(r.setV, &v); err != nil {
		t.Fatal(err)
	}
	refs := v.Input.References
	if v.TaskRef != task4448 || len(refs) != 2 || refs[0]["kind"] != "ISSUE" || refs[0]["label"] != "the issue" || refs[1]["kind"] != "PULL_REQUEST" || refs[1]["target"] != prURL4448 {
		t.Errorf("reference write: %s", r.setV)
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(r.setV, &raw)
	var input map[string]json.RawMessage
	_ = json.Unmarshal(raw["input"], &input)
	if len(input) != 1 {
		t.Errorf("the reference write sent more than references: %s", raw["input"])
	}
	var got struct {
		WhenGreen struct {
			RefAdded bool `json:"refAdded"`
		} `json:"whenGreen"`
	}
	if json.Unmarshal([]byte(r.out), &got) != nil || !got.WhenGreen.RefAdded {
		t.Errorf("--json does not say the reference was added: %s", r.out)
	}

	gh := installGH4448(t, ghSnapshot4448(headA4448, "OPEN", passed4448("build")))
	wantExit4448(t, runWhenGreen4448(t, refsReply4448(issue), "--when-green"), exitcode.Usage, "--pr")
	if gh.calls() != 0 {
		t.Error("gh was asked for a task with no PR")
	}
}

// --pr naming another PR than the one the task references is refused, and so is a --pr that is not a PR URL.
func TestWhenGreenRefusesAConflictingOrMalformedPR4448(t *testing.T) {
	installGH4448(t, ghSnapshot4448(headA4448, "OPEN", passed4448("build")))
	r := runWhenGreen4448(t, refsReply4448(prRef4448("https://github.com/acme/app/pull/8")), "--when-green", "--pr", prURL4448)
	wantExit4448(t, r, exitcode.Usage)
	if r.sets != 0 {
		t.Error("a second PR reference was written")
	}
	for _, bad := range []string{"-x", "https://github.com/acme/app/issues/9", "http://github.com/acme/app/pull/9", "acme/app#9"} {
		wantExit4448(t, runWhenGreen4448(t, refsReply4448(), "--when-green", "--pr", bad), exitcode.Usage)
	}
}

// The wait's flags need --when-green, and plain freeze still needs a head.
func TestWhenGreenFlagsNeedWhenGreen4448(t *testing.T) {
	for _, args := range [][]string{{"--timeout", "5m", headA4448}, {"--pr", prURL4448, headA4448}, {}} {
		wantExit4448(t, runWhenGreen4448(t, refsReply4448(), args...), exitcode.Usage)
	}
	for _, args := range [][]string{{"--when-green", "--timeout", "0s"}, {"--when-green", "--timeout", "25h"}} {
		wantExit4448(t, runWhenGreen4448(t, refsReply4448(prRef4448(prURL4448)), args...), exitcode.Usage)
	}
}

// gh cannot read the PR: exit 7 with gh's first line; nothing frozen.
func TestWhenGreenGHFailureExitsSeven4448(t *testing.T) {
	installGH4448(t, "ERR:HTTP 401: Bad credentials\nmore detail")
	wantExit4448(t, runWhenGreen4448(t, refsReply4448(prRef4448(prURL4448)), "--when-green"), exitcode.Unavailable, "Bad credentials")
}
