package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// amalit-cli#4387 ask 1, over amalit-server#7987: a session start and a resume carry the account label
// when one is given: --account-label, else $AMALIT_ACCOUNT_LABEL. The source is the coordinator's choice
// (team chat #205392): nothing is inferred from the usage YAML or an account profile name. The server
// records it once at a start and never changes it after, so the CLI only sends it and reports nothing.

func startWithLabelArgs(t *testing.T, env string, argv ...string) (map[string]json.RawMessage, error) {
	t.Helper()
	teamGitDir(t)
	t.Setenv("AMALIT_ACCOUNT_LABEL", env)
	freeStaffJSON := `{"data":{"workers":{"total":2,"items":[` + withLiveness(irisWorkerJSON, "false") + `,` + retiredWorkerJSON + `]}}}`
	gql, captured := captureGraphQL(t, map[string]string{
		"GetUser":          `{"data":{"user":null}}`,
		"Workers":          freeStaffJSON,
		"WorkersRoster":    freeStaffJSON,
		"TeamSessionsPage": `{"data":{"sessionsPage":{"total":1,"hasMore":false,"items":[` + endedSessionJSON + `]}}}`,
		"TeamMemoryApp":    `{"data":{"memory":{"id":"m1","appId":"capp100000000000000000000"}}}`,
		"StartTeamSession": `{"data":{"startSession":` + startedSessionJSON + `}}`,
	})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"team", "session", "start", "--as", "Iris", "--tool", "claude-code", "-m", "acme.com::eng-team", "--json", "--server", gql.URL}, argv...))
	err := root.Execute()
	return captured, err
}

func labelSentInput4387(t *testing.T, captured map[string]json.RawMessage, op string) map[string]any {
	t.Helper()
	var v struct {
		Input map[string]any `json:"input"`
	}
	raw, ok := captured[op]
	if !ok {
		t.Fatalf("%s was never sent", op)
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v.Input
}

func TestStartSendsTheAccountLabelFromTheFlag4387(t *testing.T) {
	captured, err := startWithLabelArgs(t, "", "--account-label", " claude-main ")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if got := labelSentInput4387(t, captured, "StartTeamSession")["accountLabel"]; got != "claude-main" {
		t.Errorf("accountLabel = %v, want the trimmed flag value", got)
	}
}

func TestStartSendsTheAccountLabelFromTheEnvAndTheFlagWins4387(t *testing.T) {
	captured, err := startWithLabelArgs(t, "codex-1")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if got := labelSentInput4387(t, captured, "StartTeamSession")["accountLabel"]; got != "codex-1" {
		t.Errorf("env: accountLabel = %v", got)
	}
	captured, err = startWithLabelArgs(t, "codex-1", "--account-label", "claude-main")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if got := labelSentInput4387(t, captured, "StartTeamSession")["accountLabel"]; got != "claude-main" {
		t.Errorf("the flag must win over the env: %v", got)
	}
}

// Unset, the field is omitted: null is not "none" to a server that has the field, and a server without it refuses it.
func TestStartOmitsTheAccountLabelWhenNoneIsGiven4387(t *testing.T) {
	captured, err := startWithLabelArgs(t, "")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, present := labelSentInput4387(t, captured, "StartTeamSession")["accountLabel"]; present {
		t.Errorf("an unset account label must be omitted")
	}
}

func TestResumeSendsTheAccountLabel4387(t *testing.T) {
	teamGitDir(t)
	t.Setenv("AMALIT_LAUNCH_GRANT", "")
	t.Setenv("AMALIT_ACCOUNT_LABEL", "")
	srv, calls := captureGraphQL(t, resumeStubs("CHOOSE"))
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "session", "start", "--server", srv.URL, "--account-label", "claude-main"})
	_ = root.Execute()
	if got := labelSentInput4387(t, calls, "ResumeTeamSession")["accountLabel"]; got != "claude-main" {
		t.Errorf("resume accountLabel = %v", got)
	}
	calls2 := func() map[string]json.RawMessage {
		srv, c := captureGraphQL(t, resumeStubs("CHOOSE"))
		f, _ := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"team", "session", "start", "--server", srv.URL})
		_ = root.Execute()
		return c
	}()
	if _, present := labelSentInput4387(t, calls2, "ResumeTeamSession")["accountLabel"]; present {
		t.Errorf("an unset account label must be omitted on a resume")
	}
}

// A label the server would refuse is refused here first: nothing is sent, and the value is never echoed.
func TestAccountLabelTheServerWouldRefuseIsRefusedFirst4387(t *testing.T) {
	for name, label := range map[string]string{
		"an email address": "me@example.com",
		"blank":            "   ",
		"a control char":   "a\x07b",
		"over 64 bytes":    strings.Repeat("x", 65),
	} {
		captured, err := startWithLabelArgs(t, "", "--account-label", label)
		if exitCodeFor(err) != 2 {
			t.Errorf("%s: want a usage error, got %v", name, err)
			continue
		}
		if _, sent := captured["StartTeamSession"]; sent {
			t.Errorf("%s: nothing may be sent", name)
		}
		if strings.TrimSpace(label) != "" && strings.Contains(err.Error(), strings.TrimSpace(label)) {
			t.Errorf("%s: the value must not be echoed: %v", name, err)
		}
	}
	// The same rule judges the env, naming the variable.
	_, err := startWithLabelArgs(t, "me@example.com")
	if exitCodeFor(err) != 2 || !strings.Contains(err.Error(), "AMALIT_ACCOUNT_LABEL") {
		t.Errorf("env: want a usage error naming AMALIT_ACCOUNT_LABEL, got %v", err)
	}
}

// The server refuses C0 controls and DEL and invalid UTF-8, and nothing more: a C1 control or a non-ASCII
// letter is a legal label, and invalid UTF-8 must not be sent as U+FFFD.
func TestAccountLabelFollowsTheServersCharacterRule4387(t *testing.T) {
	captured, err := startWithLabelArgs(t, "", "--account-label", "compte-é")
	if err != nil {
		t.Fatalf("a non-ASCII letter is legal: %v", err)
	}
	if got := labelSentInput4387(t, captured, "StartTeamSession")["accountLabel"]; got != "compte-é" {
		t.Errorf("accountLabel = %v", got)
	}
	for name, label := range map[string]string{"DEL": "a\x7fb", "invalid UTF-8": "a\xffb"} {
		captured, err := startWithLabelArgs(t, "", "--account-label", label)
		if exitCodeFor(err) != 2 {
			t.Errorf("%s: want a usage error, got %v", name, err)
		}
		if _, sent := captured["StartTeamSession"]; sent {
			t.Errorf("%s: nothing may be sent", name)
		}
	}
}
