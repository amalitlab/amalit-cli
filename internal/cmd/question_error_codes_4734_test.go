package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4734 (amalit-server#9710): what the CLI does with the question refusals that change changed. The CLI keeps no wording
// of its own for a question code: it shows the server's sentence and maps the code to an exit. These pins say so, so a later
// change that adds a per-code text or moves an exit has to say it did.

// The three sentences below are stand-ins: the CLI shows whatever sentence the server sends, so the tests only need one that is
// distinctive and the same for both assignee codes. They are not the server's own wording.
const (
	notMemberSentence = "That person is not someone this question can be addressed to."
	forbiddenSetter   = "Changing the App's default deciders is done by a person acting as themselves: not a worker or agent session, an App key or a run."
	forbiddenNoList   = "Only someone who manages the App chooses the first deciders of a log when the App has no default list."
)

// askWith runs `question ask` against a server whose AskQuestion answers with one coded refusal at the mutation field.
func askWith4734(t *testing.T, code, message string) (string, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "ask.json")
	if err := os.WriteFile(file, []byte(`{"title":"Pick a database"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	body := `{"data":{"askQuestion":null},"errors":[{"message":` + jsonStr1525(message) + `,"path":["askQuestion"],"extensions":{"code":"` + code + `"}}]}`
	errOut, err := runQuestionErr(t, map[string]string{"AskQuestion": body}, "ask", "LOG", "--input-file", file)
	if err == nil {
		t.Fatalf("%s: no error", code)
	}
	return errOut + "\n" + err.Error(), err
}

// Item 1: the pair of assignee codes. The server gives one sentence for both (a manager is told "cannot write", anyone else
// "not a member"), and the CLI shows that sentence for each and gives each the same exit, as before the server change: neither
// code has a mapping of its own, so the exit is the default and does not change.
func TestTheTwoAssigneeCodesShowTheSameSentenceAndExit4734(t *testing.T) {
	var texts []string
	var exits []int
	for _, code := range []string{"QUESTION_ASSIGNEE_NOT_MEMBER", "QUESTION_ASSIGNEE_CANNOT_WRITE"} {
		text, err := askWith4734(t, code, notMemberSentence)
		if !strings.Contains(text, notMemberSentence) {
			t.Errorf("%s: the server's sentence is shown as worded: %q", code, text)
		}
		texts = append(texts, text)
		exits = append(exits, exitCodeFor(err))
	}
	if texts[0] != texts[1] {
		t.Errorf("the two assignee codes read differently:\n%q\n%q", texts[0], texts[1])
	}
	if exits[0] != exits[1] || exits[0] != exitcode.Error {
		t.Errorf("exits = %v, want both %d (no mapping of their own, unchanged)", exits, exitcode.Error)
	}
}

// Item 2: QUESTION_FORBIDDEN for the two new cases shows the server's words and keeps exit 8; item 3: QUESTION_INVALID keeps
// its own exit and its own text, apart from FORBIDDEN's; item 6: a code the CLI does not know shows the server's message.
func TestForbiddenInvalidAndUnknownCodesKeepTheirOwnTextAndExit4734(t *testing.T) {
	for name, c := range map[string]struct {
		code, message string
		exit          int
	}{
		"forbidden, a non-manager making a log with no deciders": {"QUESTION_FORBIDDEN", forbiddenNoList, exitcode.Forbidden},
		"forbidden, a worker or App key setting the App list":    {"QUESTION_FORBIDDEN", forbiddenSetter, exitcode.Forbidden},
		"invalid, another cause":                                 {"QUESTION_INVALID", "title: required", exitcode.Usage},
		"a code the CLI does not know":                           {"QUESTION_SOMETHING_NEW_4734", "a sentence only the server has", exitcode.Error},
	} {
		t.Run(name, func(t *testing.T) {
			text, err := askWith4734(t, c.code, c.message)
			if !strings.Contains(text, c.message) {
				t.Errorf("the server's sentence is shown as worded: %q", text)
			}
			if got := exitCodeFor(err); got != c.exit {
				t.Errorf("exit = %d, want %d", got, c.exit)
			}
			// No code of the CLI's own wording is added to the sentence for the permission and unknown cases.
			if c.code != "QUESTION_INVALID" && strings.Contains(strings.ReplaceAll(text, c.message, ""), "QUESTION_") {
				t.Errorf("the text names a code beside the server's sentence: %q", text)
			}
		})
	}
}

// Item 4: `question list --awaiting-me` shows what the server returns and filters nothing itself: a question the server
// still returns whose assignee is someone else is listed, and so is one with no assignee.
func TestListAwaitingMeShowsEveryItemTheServerReturns4734(t *testing.T) {
	other := strings.NewReplacer(`"code":"QA"`, `"code":"QB"`, `"id":"q1"`, `"id":"q2"`, `"title":"Pick a db"`, `"title":"Second one"`,
		`"effectiveAssigneeId":"u2"`, `"effectiveAssigneeId":"u9"`).Replace(questionJSON)
	page := `{"data":{"questions":{"total":2,"items":[` + questionJSON + `,` + other + `]}}}`
	c, out, err := runQuestion(t, map[string]string{"Questions": page}, "list", "--awaiting-me")
	if err != nil {
		t.Fatal(err)
	}
	if v := questionOnlyOp(t, c, "Questions"); v["awaitingMe"] != true {
		t.Errorf("awaitingMe is sent as asked: %v", v)
	}
	for _, want := range []string{"Pick a db", "Second one", "QA", "QB"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q: the client must not filter what the server returns:\n%s", want, out)
		}
	}
}
