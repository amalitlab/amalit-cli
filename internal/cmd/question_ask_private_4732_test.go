package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4732 (amalit-server#9642, #9712): `question ask --private` asks one App member privately. The CLI refuses a malformed
// private ask before any call, shows "Private: yes", and never prints or fills in the node behind a private question.

func askFileWith4732(t *testing.T, body string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "ask.json")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestAskPrivateSendsPrivateAndAssignee4732(t *testing.T) {
	c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, "ask", "--app", "A", "--input-file", askFile4731(t), "--private", "--assignee", "u2")
	if err != nil {
		t.Fatal(err)
	}
	in := questionOnlyOp(t, c, "AskQuestion")["input"].(map[string]any)
	if in["private"] != true || in["assignee"] != "u2" {
		t.Fatalf("input: %v", in)
	}
}

func TestAskPrivateFromFileKeyIsChecked4732(t *testing.T) {
	file := askFileWith4732(t, `{"title":"t","private":true}`)
	c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, "ask", "--app", "A", "--input-file", file)
	if exitCodeFor(err) != exitcode.Usage || len(c.ops) != 0 {
		t.Fatalf("a private key with no assignee must be refused before any call: %v %v", err, c.ops)
	}
}

func TestAskPrivateRefusedBeforeAnyCall4732(t *testing.T) {
	for name, tc := range map[string]struct {
		file string
		args []string
		want string
	}{
		"no assignee":        {`{"title":"t"}`, []string{"--private"}, "--assignee"},
		"blank assignee":     {`{"title":"t"}`, []string{"--private", "--assignee", " "}, "--assignee"},
		"two assignees":      {`{"title":"t"}`, []string{"--private", "--assignee", "u1,u2"}, "one"},
		"two spaced":         {`{"title":"t"}`, []string{"--private", "--assignee", "u1 u2"}, "one"},
		"deciders in file":   {`{"title":"t","deciders":["u1"]}`, []string{"--private", "--assignee", "u2"}, "deciders"},
		"empty deciders":     {`{"title":"t","deciders":[]}`, []string{"--private", "--assignee", "u2"}, "deciders"},
		"file private no as": {`{"title":"t","private":true,"assignee":"u1,u2"}`, nil, "one"},
	} {
		t.Run(name, func(t *testing.T) {
			c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, append([]string{"ask", "--app", "A", "--input-file", askFileWith4732(t, tc.file)}, tc.args...)...)
			if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("err = %v, want a usage refusal", err)
			}
			if len(c.ops) != 0 {
				t.Errorf("a call was made: %v", c.ops)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the refusal should name %q: %v", tc.want, err)
			}
		})
	}
}

// Asking without --private is unchanged: no private key on the wire, and a deciders-less assignee ask still works.
func TestAskWithoutPrivateUnchanged4732(t *testing.T) {
	c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, "ask", "--app", "A", "--input-file", askFileWith4732(t, `{"title":"t","deciders":["u1"]}`), "--assignee", "u1,u2")
	if err != nil {
		t.Fatal(err)
	}
	in := questionOnlyOp(t, c, "AskQuestion")["input"].(map[string]any)
	if _, sent := in["private"]; sent {
		t.Errorf("private must be omitted, never null or false, when not asked: %v", in)
	}
}

func TestAskPrivateRefusalsShowHints4732(t *testing.T) {
	for name, c := range map[string]struct {
		code, message, hint string
		exit                int
	}{
		"asker refused": {"QUESTION_PRIVATE_ASKER_REFUSED", "A private question cannot be asked by an App key.", "without --private", exitcode.Forbidden},
		"unavailable":   {"QUESTION_PRIVATE_UNAVAILABLE", "The member's memory cannot take it.", "ask without --private", exitcode.Conflict},
	} {
		t.Run(name, func(t *testing.T) {
			body := `{"data":{"askQuestion":null},"errors":[{"message":` + jsonStr1525(c.message) + `,"path":["askQuestion"],"extensions":{"code":"` + c.code + `"}}]}`
			errOut, err := runQuestionErr(t, map[string]string{"AskQuestion": body}, "ask", "--app", "A", "--input-file", askFile4731(t), "--private", "--assignee", "u2")
			if err == nil {
				t.Fatal("no error")
			}
			text := errOut + "\n" + err.Error()
			if !strings.Contains(text, c.message+"\nNext: ") || !strings.Contains(text, c.hint) {
				t.Errorf("the sentence as worded, then its own hint line containing %q: %q", c.hint, text)
			}
			if got := exitCodeFor(err); got != c.exit {
				t.Errorf("exit = %d, want %d", got, c.exit)
			}
		})
	}
}

func TestQuestionShowsPrivate4732(t *testing.T) {
	priv := strings.Replace(questionJSON, `"code":"QA",`, `"code":"QA","private":true,`, 1)
	_, out, err := runQuestion(t, map[string]string{"AskQuestion": `{"data":{"askQuestion":` + priv + `}}`}, "ask", "--app", "A", "--input-file", askFile4731(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Private: yes") {
		t.Errorf("a private question says so: %q", out)
	}
	_, out, err = runQuestion(t, map[string]string{"AskQuestion": askOK4731}, "ask", "--app", "A", "--input-file", askFile4731(t))
	if err != nil || strings.Contains(out, "Private") {
		t.Errorf("a public question says nothing of it: %v %q", err, out)
	}
	_, js, err := runQuestion(t, map[string]string{"AskQuestion": `{"data":{"askQuestion":` + priv + `}}`}, "--json", "ask", "--app", "A", "--input-file", askFile4731(t))
	if err != nil || !strings.Contains(js, `"private": true`) && !strings.Contains(js, `"private":true`) {
		t.Errorf("--json carries private: %v %q", err, js)
	}
	if strings.Contains(js, `"node"`) {
		t.Errorf("the CLI never prints a node for a question: %q", js)
	}
}

func TestQuestionListMarksPrivate4732(t *testing.T) {
	priv := strings.Replace(questionJSON, `"code":"QA",`, `"code":"QA","private":true,`, 1)
	_, out, err := runQuestion(t, map[string]string{"Questions": `{"data":{"questions":{"total":1,"items":[` + priv + `]}}}`}, "list", "--app", "A")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "QA (private)") {
		t.Errorf("list marks a private question: %q", out)
	}
}
