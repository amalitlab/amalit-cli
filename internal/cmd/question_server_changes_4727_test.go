package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4727 (amalit-server#9655, #9576 part A): the five server changes the question command follows. Each group below pins
// one of them; the wording of a refusal is the server's, never the CLI's (cli#4734).

// runQuestionBoth is runQuestion with stderr kept too: the "N of M" line and the assigned-to-others line go there.
func runQuestionBoth4727(t *testing.T, responses map[string]string, args ...string) (c *questionCall, stdout, stderr string, err error) {
	t.Helper()
	c = &questionCall{vars: map[string]map[string]any{}, raw: map[string]json.RawMessage{}}
	gql, captured := captureGraphQLFunc(t, func(op string) string {
		c.ops = append(c.ops, op)
		return responses[op]
	})
	f, out := testFactory(t)
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"question"}, args...), "--server", gql.URL))
	err = root.Execute()
	for op, raw := range captured {
		c.raw[op] = raw
		v := map[string]any{}
		_ = json.Unmarshal(raw, &v)
		c.vars[op] = v
	}
	return c, out.String(), errOut.String(), err
}

func pageWith4727(assigned int) string {
	return `{"data":{"questions":{"total":1,"assignedToOthers":` + itoa4727(assigned) + `,"items":[` + questionJSON + `]}}}`
}

func itoa4727(n int) string { b, _ := json.Marshal(n); return string(b) }

// --- 1. the count and the argument ---

func TestListSendsAssignedToOthersOnlyWhenAsked4727(t *testing.T) {
	c, _, _, err := runQuestionBoth4727(t, map[string]string{"Questions": pageWith4727(0)}, "list", "--awaiting-me", "--assigned-to-others")
	if err != nil {
		t.Fatal(err)
	}
	v := questionOnlyOp(t, c, "Questions")
	if v["assignedToOthers"] != true || v["awaitingMe"] != true {
		t.Errorf("--awaiting-me --assigned-to-others is sent as both true: %v", v)
	}
	c, _, _, err = runQuestionBoth4727(t, map[string]string{"Questions": pageWith4727(0)}, "list", "--awaiting-me")
	if err != nil {
		t.Fatal(err)
	}
	if _, sent := questionOnlyOp(t, c, "Questions")["assignedToOthers"]; sent {
		t.Error("assignedToOthers is omitted when the flag is not given (omitted keeps the server default)")
	}
}

func TestListAssignedToOthersAlsoOnTheSearchDocument4727(t *testing.T) {
	page := `{"data":{"questions":{"total":0,"assignedToOthers":2,"items":[]}}}`
	c, _, _, err := runQuestionBoth4727(t, map[string]string{"QuestionsSearch": page}, "list", "--awaiting-me", "--assigned-to-others", "--search", "db")
	if err != nil {
		t.Fatal(err)
	}
	if v := questionOnlyOp(t, c, "QuestionsSearch"); v["assignedToOthers"] != true {
		t.Errorf("the search document carries it too: %v", v)
	}
}

// The server reads assignedToOthers only with awaitingMe: true, so a flag without it would list the wrong thing in silence.
func TestListAssignedToOthersNeedsAwaitingMe4727(t *testing.T) {
	// The control: the flag with its scope is accepted (an unknown flag is a usage error too, so the refusals below alone prove nothing).
	if c, _, _, err := runQuestionBoth4727(t, map[string]string{"Questions": pageWith4727(0)}, "list", "--awaiting-me", "--assigned-to-others"); err != nil || len(c.ops) != 1 {
		t.Fatalf("the accepted form: %v %v", err, c.ops)
	}
	for _, args := range [][]string{
		{"list", "--app", "A", "--assigned-to-others"},
		{"list", "--awaiting-me=false", "--app", "A", "--assigned-to-others"},
		{"list", "--log", "L", "--assigned-to-others=false"},
	} {
		c, _, _, err := runQuestionBoth4727(t, nil, args...)
		if err == nil || exitCodeFor(err) != exitcode.Usage {
			t.Errorf("%v: want a usage refusal, got %v", args, err)
		}
		if len(c.ops) != 0 {
			t.Errorf("%v: a request went out: %v", args, c.ops)
		}
	}
}

func TestListShowsTheAssignedToOthersCount4727(t *testing.T) {
	_, out, errOut, err := runQuestionBoth4727(t, map[string]string{"Questions": pageWith4727(3)}, "list", "--awaiting-me")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out+errOut, "3 assigned to others") || !strings.Contains(errOut, "--assigned-to-others") {
		t.Errorf("the count and the way to list them are shown:\nout=%q\nerr=%q", out, errOut)
	}
	_, out, errOut, err = runQuestionBoth4727(t, map[string]string{"Questions": pageWith4727(0)}, "list", "--awaiting-me")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out+errOut, "assigned to others") {
		t.Errorf("nothing is said when the count is 0:\n%q %q", out, errOut)
	}
}

func TestListJSONCarriesAssignedToOthers4727(t *testing.T) {
	_, out, _, err := runQuestionBoth4727(t, map[string]string{"Questions": pageWith4727(4)}, "list", "--awaiting-me", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var page map[string]any
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatal(err)
	}
	if page["assignedToOthers"] != float64(4) || page["total"] != float64(1) {
		t.Errorf("the page has total and assignedToOthers: %v", page)
	}
}

// --- 2. the narrower awaiting-me is a behaviour change the help and the release note say ---

func TestAwaitingMeHelpSaysTheCountShrank4727(t *testing.T) {
	out, _ := runQuestionRoot4727(t, "question", "list", "--help")
	for _, want := range []string{"assigned to someone else", "--assigned-to-others", "plus assignedToOthers"} {
		if !strings.Contains(out, want) {
			t.Errorf("list --help lacks %q:\n%s", want, out)
		}
	}
}

func TestAwaitingMeReleaseNoteExists4727(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "release-notes", "question-awaiting-me-narrower-4727.md"))
	if err != nil {
		t.Fatalf("the release note for the narrower awaiting-me: %v", err)
	}
	for _, want := range []string{"--awaiting-me", "assigned to someone else", "--assigned-to-others"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the release note lacks %q", want)
		}
	}
}

func runQuestionRoot4727(t *testing.T, args ...string) (string, error) {
	t.Helper()
	gql, _ := captureGraphQLFunc(t, func(string) string { return "" })
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetOut(out)
	root.SetArgs(append(args, "--server", gql.URL))
	err := root.Execute()
	return out.String(), err
}

// --- 3. an assignee who is any App member who can write the log ---

func TestAskAssigneeHelpNamesMembersAndTheThreeCodes4727(t *testing.T) {
	for _, cmd := range []string{"ask", "amend"} {
		out, _ := runQuestionRoot4727(t, "question", cmd, "--help")
		if strings.Contains(out, "must be one of its deciders") {
			t.Errorf("%s --help still says the assignee must be a decider:\n%s", cmd, out)
		}
		if !strings.Contains(out, "member of the App") {
			t.Errorf("%s --help does not say a member of the App may be named:\n%s", cmd, out)
		}
	}
	out, _ := runQuestionRoot4727(t, "question", "ask", "--help")
	for _, code := range []string{"QUESTION_ASSIGNEE_NOT_MEMBER", "QUESTION_ASSIGNEE_CANNOT_WRITE", "QUESTION_AUTHORIZING_NOT_ADDRESSABLE"} {
		if !strings.Contains(out, code) {
			t.Errorf("ask --help does not name %s", code)
		}
	}
}

func TestAuthorizingNotAddressableIsShownAsTheServerWordsIt4727(t *testing.T) {
	const sentence = "An authorizing question can be addressed only to a default decider."
	text, err := askWith4734(t, "QUESTION_AUTHORIZING_NOT_ADDRESSABLE", sentence)
	if !strings.Contains(text, sentence) {
		t.Errorf("the server's sentence is shown as worded: %q", text)
	}
	if exitCodeFor(err) != exitcode.Error {
		t.Errorf("no exit of its own: want %d, got %d", exitcode.Error, exitCodeFor(err))
	}
}

// --- 4. the App-wide default deciders ---

const appDeciders4727 = `{"appId":"a1","deciderIds":["u2","u3"],"deciders":[{"id":"u2","name":"Bo","handle":"bo","urn":null},{"id":"u3","name":"Cy","handle":"cy","urn":null}]}`

func TestDecidersGetReadsTheAppList4727(t *testing.T) {
	c, out, _, err := runQuestionBoth4727(t, map[string]string{"AppQuestionDeciders": `{"data":{"appQuestionDeciders":` + appDeciders4727 + `}}`},
		"deciders", "get", "hrn:app:acme.com:ops", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if v := questionOnlyOp(t, c, "AppQuestionDeciders"); v["appRef"] != "hrn:app:acme.com:ops" {
		t.Errorf("the App ref goes as typed: %v", v)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got["appId"] != "a1" || len(got["deciderIds"].([]any)) != 2 || got["chosen"] != true {
		t.Errorf("shape: %v", got)
	}
}

// null is "no list chosen yet" (or an App the caller cannot read): an answer, not a failure, and the JSON keeps its arrays.
func TestDecidersGetNullMeansNoListYet4727(t *testing.T) {
	_, out, _, err := runQuestionBoth4727(t, map[string]string{"AppQuestionDeciders": `{"data":{"appQuestionDeciders":null}}`},
		"deciders", "get", "A", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got["chosen"] != false || got["deciderIds"] == nil || got["deciders"] == nil {
		t.Errorf("chosen false with [] arrays, not null: %v", got)
	}
}

func TestDecidersSetSendsTheListAndTheReason4727(t *testing.T) {
	c, _, _, err := runQuestionBoth4727(t, map[string]string{"SetAppQuestionDeciders": `{"data":{"setAppQuestionDeciders":` + appDeciders4727 + `}}`},
		"deciders", "set", "A", "--decider", "u2,u3", "--reason", "Ada took over")
	if err != nil {
		t.Fatal(err)
	}
	v := questionOnlyOp(t, c, "SetAppQuestionDeciders")
	if v["appRef"] != "A" || v["reason"] != "Ada took over" {
		t.Errorf("vars: %v", v)
	}
	if d, _ := v["deciders"].([]any); len(d) != 2 || d[0] != "u2" || d[1] != "u3" {
		t.Errorf("deciders: %v", v["deciders"])
	}
}

// The set decides who may answer every question of the App: no list and no reason are refused before any call.
func TestDecidersSetRefusesMissingPartsBeforeAnyCall4727(t *testing.T) {
	if c, _, _, err := runQuestionBoth4727(t, map[string]string{"SetAppQuestionDeciders": `{"data":{"setAppQuestionDeciders":` + appDeciders4727 + `}}`}, "deciders", "set", "A", "--decider", "u2", "--reason", "r"); err != nil || len(c.ops) != 1 {
		t.Fatalf("the accepted form: %v %v", err, c.ops)
	}
	for _, args := range [][]string{
		{"deciders", "set", "A", "--reason", "r"},
		{"deciders", "set", "A", "--decider", "u2"},
		{"deciders", "set", "A", "--decider", "u2", "--reason", "  "},
		{"deciders", "set", " ", "--decider", "u2", "--reason", "r"},
	} {
		c, _, _, err := runQuestionBoth4727(t, nil, args...)
		if err == nil || exitCodeFor(err) != exitcode.Usage || len(c.ops) != 0 {
			t.Errorf("%v: want usage and no call, got %v %v", args, err, c.ops)
		}
	}
}

func TestLogCreateWithoutDeciderTakesTheAppList4727(t *testing.T) {
	c, _, _, err := runQuestionBoth4727(t, map[string]string{"CreateQuestionLog": `{"data":{"createQuestionLog":` + questionLogJSON + `}}`},
		"log", "create", "M", "--loc", "questions")
	if err != nil {
		t.Fatal(err)
	}
	if _, sent := questionOnlyOp(t, c, "CreateQuestionLog")["defaultDeciders"]; sent {
		t.Error("defaultDeciders is omitted, not sent as null or [], so the server takes the App's list")
	}
}

func TestAppWideRefusalIsShownAsTheServerWordsIt4727(t *testing.T) {
	const sentence = "This App has one list of default deciders; change it with the App's list."
	body := `{"data":{"setQuestionLogDeciders":null},"errors":[{"message":"` + sentence + `","path":["setQuestionLogDeciders"],"extensions":{"code":"QUESTION_DECIDERS_ARE_APP_WIDE"}}]}`
	errOut, err := runQuestionErr(t, map[string]string{"SetQuestionLogDeciders": body},
		"log", "set-deciders", "L", "--decider", "u9", "--expected-revision", "2", "--reason", "r")
	if err == nil || !strings.Contains(errOut+"\n"+err.Error(), sentence) {
		t.Errorf("the server's sentence is shown: %v %q", err, errOut)
	}
	out, _ := runQuestionRoot4727(t, "question", "log", "set-deciders", "--help")
	if !strings.Contains(out, "question deciders set") {
		t.Errorf("set-deciders --help points to the App-wide list:\n%s", out)
	}
}

// --- 5. rename a log ---

func TestLogRenameSendsTheRevisionAndTheReason4727(t *testing.T) {
	c, out, _, err := runQuestionBoth4727(t, map[string]string{"RenameQuestionLog": `{"data":{"renameQuestionLog":` + questionLogJSON + `}}`},
		"log", "rename", "hrn:node:acme.com:kb:questions", "--name", "Questions for Holger", "--expected-revision", "2", "--reason", "clearer")
	if err != nil {
		t.Fatal(err)
	}
	v := questionOnlyOp(t, c, "RenameQuestionLog")
	if v["logRef"] != "hrn:node:acme.com:kb:questions" || v["name"] != "Questions for Holger" || v["expectedRevision"] != float64(2) || v["reason"] != "clearer" {
		t.Errorf("vars: %v", v)
	}
	if !strings.Contains(out, "renamed") {
		t.Errorf("the text says it renamed: %q", out)
	}
}

func TestLogRenameRefusesMissingPartsBeforeAnyCall4727(t *testing.T) {
	if c, _, _, err := runQuestionBoth4727(t, map[string]string{"RenameQuestionLog": `{"data":{"renameQuestionLog":` + questionLogJSON + `}}`}, "log", "rename", "L", "--name", "N", "--expected-revision", "2", "--reason", "r"); err != nil || len(c.ops) != 1 {
		t.Fatalf("the accepted form: %v %v", err, c.ops)
	}
	for _, args := range [][]string{
		{"log", "rename", "L", "--expected-revision", "2", "--reason", "r"},
		{"log", "rename", "L", "--name", "N", "--reason", "r"},
		{"log", "rename", "L", "--name", "N", "--expected-revision", "2"},
		{"log", "rename", "L", "--name", "  ", "--expected-revision", "2", "--reason", "r"},
		{"log", "rename", " ", "--name", "N", "--expected-revision", "2", "--reason", "r"},
	} {
		c, _, _, err := runQuestionBoth4727(t, nil, args...)
		if err == nil || exitCodeFor(err) != exitcode.Usage || len(c.ops) != 0 {
			t.Errorf("%v: want usage and no call, got %v %v", args, err, c.ops)
		}
	}
}

// UX F3 (cli#4727): with no scope at all the refusal names the real cause, not the missing scope.
func TestAssignedToOthersAloneSaysItNeedsAwaitingMe4727(t *testing.T) {
	_, _, _, err := runQuestionBoth4727(t, nil, "list", "--assigned-to-others")
	if err == nil || !strings.Contains(err.Error(), "--awaiting-me") || !strings.Contains(err.Error(), "--assigned-to-others") {
		t.Errorf("the refusal names the flag and what it needs: %v", err)
	}
}

// BLIND P3: the search document's returned count is shown too, and an empty --decider is a usage error, not an omitted list.
func TestSearchListShowsTheAssignedToOthersCount4727(t *testing.T) {
	page := `{"data":{"questions":{"total":0,"assignedToOthers":2,"items":[]}}}`
	_, _, errOut, err := runQuestionBoth4727(t, map[string]string{"QuestionsSearch": page}, "list", "--awaiting-me", "--search", "db")
	if err != nil || !strings.Contains(errOut, "2 assigned to others") {
		t.Errorf("the search page's count is shown: %v %q", err, errOut)
	}
}

func TestLogCreateEmptyDeciderIsRefused4727(t *testing.T) {
	c, _, _, err := runQuestionBoth4727(t, nil, "log", "create", "M", "--loc", "q", "--decider", "")
	if err == nil || exitCodeFor(err) != exitcode.Usage || len(c.ops) != 0 {
		t.Errorf("want usage and no call, got %v %v", err, c.ops)
	}
}

// LOCAL P3: the text of a null answer says no list is chosen (and nothing claims a list).
func TestDecidersGetNullTextSaysNoneChosen4727(t *testing.T) {
	_, out, _, err := runQuestionBoth4727(t, map[string]string{"AppQuestionDeciders": `{"data":{"appQuestionDeciders":null}}`}, "deciders", "get", "A")
	if err != nil || !strings.Contains(out, "no default deciders are chosen for A") {
		t.Errorf("text: %v %q", err, out)
	}
}

// QA P3: on the assigned-to-others list itself the stderr line does not say they were left out of it.
func TestAssignedToOthersListDoesNotSayLeftOut4727(t *testing.T) {
	_, _, errOut, err := runQuestionBoth4727(t, map[string]string{"Questions": pageWith4727(1)}, "list", "--awaiting-me", "--assigned-to-others")
	if err != nil || !strings.Contains(errOut, "1 assigned to others") || strings.Contains(errOut, "left out") {
		t.Errorf("stderr: %v %q", err, errOut)
	}
}
