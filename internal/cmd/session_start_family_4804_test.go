package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4804: a by-hand `session start --as <w>` recorded no model family, so the worker read NO_FAMILY on the roster and the
// matcher could not place it. The start now reports the model the launching tool itself recorded (for --tool), which is what
// the server derives the family from (cor:agt:060:04), or the --family the caller states; when neither is available it says
// so on stderr and sends neither. Nothing is guessed from the worker's name, the host, or the tool's name alone.

const (
	nativeID4804 = "693233eb-7c31-4348-bea4-e77b622c60fd"
	model4804    = "claude-sonnet-5-5"
)

// claudeTool4804 stands the test process up as a Claude Code session whose transcript names model4804.
func claudeTool4804(t *testing.T) { claudeToolModel4804(t, model4804) }

// claudeToolModel4804 is claudeTool4804 for a transcript that names model.
func claudeToolModel4804(t *testing.T, model string) {
	t.Helper()
	cfg := t.TempDir()
	dir := filepath.Join(cfg, "projects", "-work")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","sessionId":"` + nativeID4804 + `","message":{"model":"` + model + `","role":"assistant"}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, nativeID4804+".jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	t.Setenv("CLAUDE_CODE_SESSION_ID", nativeID4804)
}

// noTool4804 is a process that is no native session of either tool.
func noTool4804(t *testing.T) {
	t.Helper()
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "")
}

type start4804 struct {
	vars   map[string]any
	gitDir string
	errOut string
	err    error
	code   int
}

// byHandStart4804 runs the by-hand bind the AT0.20041 pilot uses and returns the StartTeamSession variables it sent.
func byHandStart4804(t *testing.T, extra map[string]string, args ...string) start4804 {
	t.Helper()
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	gitDir := teamGitDir(t)
	responses := bindFixtures4537(map[string]string{
		"StartTeamSession": `{"data":{"startSession":` + startedSessionJSON + `}}`,
	})
	for k, v := range extra {
		responses[k] = v
	}
	gql, captured := captureGraphQL(t, responses)
	r := exec4537(t, gql.URL, append([]string{"team", "session", "start", "--as", "Iris", "-m", "acme.com::eng-team"}, args...)...)
	out := start4804{gitDir: gitDir, errOut: r.errOut, err: r.err, code: r.code}
	if raw, ok := captured["StartTeamSession"]; ok {
		var v struct {
			Input map[string]any `json:"input"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		out.vars = v.Input
	}
	return out
}

// Condition 4, the issue's test: a fresh by-hand bind from a Claude Code session sends the model that session runs, which is
// what the server classifies into the family on the roster. Dropping the write turns this red.
func TestByHandStartReportsTheLaunchingToolsModel4804(t *testing.T) {
	claudeTool4804(t)
	got := byHandStart4804(t, nil, "--tool", "claude-code")
	if got.err != nil {
		t.Fatalf("start: %v\n%s", got.err, got.errOut)
	}
	if got.vars["llmModel"] != model4804 {
		t.Errorf("llmModel = %v, want %q: the bind recorded no model, so the server has nothing to classify", got.vars["llmModel"], model4804)
	}
	if _, sent := got.vars["family"]; sent {
		t.Errorf("family %v was sent without --family: the CLI classifies nothing, the server derives it from the model", got.vars["family"])
	}
	if strings.Contains(got.errOut, "family not recorded") {
		t.Errorf("a recorded model must not print the not-recorded note:\n%s", got.errOut)
	}
}

// --family states the family outright and is sent as typed; it overrides the tool's report, which is not read, so no model rides.
func TestByHandStartFamilyFlagIsSentAsTyped4804(t *testing.T) {
	claudeTool4804(t)
	got := byHandStart4804(t, nil, "--tool", "claude-code", "--family", "glm")
	if got.err != nil {
		t.Fatalf("start: %v\n%s", got.err, got.errOut)
	}
	if got.vars["family"] != "glm" {
		t.Errorf("family = %v, want glm", got.vars["family"])
	}
	if _, sent := got.vars["llmModel"]; sent {
		t.Errorf("llmModel %v was sent beside --family: the stated family overrides the tool's report, which is not read", got.vars["llmModel"])
	}
	if strings.Contains(got.errOut, "family not recorded") {
		t.Errorf("an explicit family must not print the not-recorded note:\n%s", got.errOut)
	}
}

// --family with no tool report: the family alone is sent, and nothing is read or invented for the model.
func TestByHandStartFamilyWithoutAToolReport4804(t *testing.T) {
	noTool4804(t)
	got := byHandStart4804(t, nil, "--family", "codex")
	if got.err != nil {
		t.Fatalf("start: %v\n%s", got.err, got.errOut)
	}
	if got.vars["family"] != "codex" {
		t.Errorf("family = %v, want codex", got.vars["family"])
	}
	if _, sent := got.vars["llmModel"]; sent {
		t.Errorf("llmModel %v was invented", got.vars["llmModel"])
	}
}

// Condition 1: no --family, no --model, and no report to read: the start says so, names the repair, and sends neither. Each row is
// a different way for the source to be absent; none falls back to a guess.
func TestByHandStartWithNoSourceSaysSoAndSendsNothing4804(t *testing.T) {
	for name, setup := range map[string]struct {
		prep func(*testing.T)
		args []string
	}{
		"no --tool":                   {func(t *testing.T) { claudeTool4804(t) }, nil},
		"a tool this CLI cannot read": {func(t *testing.T) { claudeTool4804(t) }, []string{"--tool", "some-ide"}},
		"the tool's own session is not this process": {noTool4804, []string{"--tool", "claude-code"}},
	} {
		t.Run(name, func(t *testing.T) {
			setup.prep(t)
			got := byHandStart4804(t, nil, setup.args...)
			if got.err != nil {
				t.Fatalf("start: %v\n%s", got.err, got.errOut)
			}
			for _, k := range []string{"family", "llmModel"} {
				if v, sent := got.vars[k]; sent {
					t.Errorf("%s = %v was sent with no source for it", k, v)
				}
			}
			for _, want := range []string{"family not recorded", "amalit team session set-model"} {
				if !strings.Contains(got.errOut, want) {
					t.Errorf("stderr lacks %q:\n%s", want, got.errOut)
				}
			}
		})
	}
}

// The worker's name and the host never stand in for a family: a start for Iris on a host named like a family still sends none.
func TestByHandStartNeverGuessesFromNameOrHost4804(t *testing.T) {
	noTool4804(t)
	got := byHandStart4804(t, nil, "--host", "claude-team-holger", "--tool", "claude-code")
	if got.err != nil {
		t.Fatalf("start: %v\n%s", got.err, got.errOut)
	}
	if v, sent := got.vars["family"]; sent {
		t.Errorf("family %v was guessed", v)
	}
}

// Condition 2, as ruled (a): one format check with set-model, and no client list. A value set-model refuses is refused here, before
// anything is sent. The server does not refuse an unknown token today (amalit-server#10032), so the refusal below is a FAKE server's:
// it pins only that whatever refusal the server gives comes back whole and leaves no session and no binding.
func TestByHandStartRefusesABadFamily4804(t *testing.T) {
	noTool4804(t)
	for _, bad := range []string{" claude", "claude ", "a\nb", strings.Repeat("x", 129)} {
		got := byHandStart4804(t, nil, "--family", bad)
		if got.err == nil || exitCodeFor(got.err) != exitcode.Usage || got.vars != nil {
			t.Errorf("--family %q: err=%v sent=%v, want a usage refusal with nothing sent", bad, got.err, got.vars)
		}
	}
	refusal := `{"errors":[{"message":"Unknown family \"wat\". Known families: claude, codex, glm, kimi.","extensions":{"code":"BAD_USER_INPUT"}}],"data":null}`
	got := byHandStart4804(t, map[string]string{"StartTeamSession": refusal}, "--family", "wat")
	if got.err == nil || !strings.Contains(got.err.Error(), "Known families: claude, codex, glm, kimi") {
		t.Fatalf("the server's list must reach the caller: %v", got.err)
	}
	if filesUnder4804(t, got.gitDir) != 0 {
		t.Errorf("a refused start left a binding behind")
	}
}

// Condition 3: the start writes the session it creates and no other. The only operation that can carry a family or a model is the
// StartTeamSession, and no UpdateTeamSession (the set-model door, addressed by session id) is sent by the start. Both ways of
// recording a family are run: --family, and the launching tool's report (no flag).
func TestByHandStartWritesOnlyItsOwnSession4804(t *testing.T) {
	for name, tc := range map[string]struct {
		args  []string
		field string
		want  string
	}{
		"--family":          {[]string{"--tool", "claude-code", "--family", "claude"}, "family", "claude"},
		"the tool's report": {[]string{"--tool", "claude-code"}, "llmModel", model4804},
	} {
		t.Run(name, func(t *testing.T) {
			claudeTool4804(t)
			isolate4537(t)
			t.Setenv("AMALIT_TOKEN", person4537)
			teamGitDir(t)
			gql, captured := captureGraphQL(t, bindFixtures4537(map[string]string{
				"StartTeamSession":  `{"data":{"startSession":` + startedSessionJSON + `}}`,
				"UpdateTeamSession": `{"data":{"updateSession":` + startedSessionJSON + `}}`,
			}))
			r := exec4537(t, gql.URL, append([]string{"team", "session", "start", "--as", "Iris", "-m", "acme.com::eng-team"}, tc.args...)...)
			if r.err != nil {
				t.Fatalf("start: %v\n%s", r.err, r.errOut)
			}
			if _, wrote := captured["UpdateTeamSession"]; wrote {
				t.Errorf("the start wrote a session by id: a second door for the family")
			}
			var v struct {
				Input map[string]any `json:"input"`
			}
			_ = json.Unmarshal(captured["StartTeamSession"], &v)
			if v.Input["id"] == nil || v.Input[tc.field] != tc.want {
				t.Errorf("the %s rides the new session's own start: %v", tc.field, v.Input)
			}
		})
	}
}

// --json stays one document on stdout: the not-recorded note goes to stderr only.
func TestByHandStartNoteNeverTouchesJSONStdout4804(t *testing.T) {
	noTool4804(t)
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	teamGitDir(t)
	gql, _ := captureGraphQL(t, bindFixtures4537(map[string]string{"StartTeamSession": `{"data":{"startSession":` + startedSessionJSON + `}}`}))
	r := exec4537(t, gql.URL, "team", "session", "start", "--as", "Iris", "-m", "acme.com::eng-team", "--json")
	if r.err != nil {
		t.Fatalf("start: %v\n%s", r.err, r.errOut)
	}
	if !strings.Contains(r.errOut, "family not recorded") {
		t.Errorf("no note on stderr:\n%s", r.errOut)
	}
	if strings.Contains(r.out, "family not recorded") {
		t.Errorf("the note reached stdout:\n%s", r.out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(r.out), &doc); err != nil {
		t.Errorf("stdout is not one JSON document: %v\n%s", err, r.out)
	}
}

// filesUnder4804 counts the regular files below dir: the fixture's git dir holds nothing but a binding this command wrote.
func filesUnder4804(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			n++
		}
		return nil
	})
	return n
}

// A transcript that records an alias (not a full model id) is not a model report: nothing is sent and the start says so.
func TestByHandStartRefusesAnAliasFromTheTranscript4804(t *testing.T) {
	claudeToolModel4804(t, "sonnet")
	got := byHandStart4804(t, nil, "--tool", "claude-code")
	if got.err != nil {
		t.Fatalf("start: %v\n%s", got.err, got.errOut)
	}
	if v, sent := got.vars["llmModel"]; sent {
		t.Errorf("an alias %v was sent as the model", v)
	}
	if !strings.Contains(got.errOut, "family not recorded") {
		t.Errorf("no note for an unusable report:\n%s", got.errOut)
	}
}
