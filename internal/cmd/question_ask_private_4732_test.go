package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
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
	c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, "ask", "LOG", "--input-file", askFile4731(t), "--private", "--assignee", "u2")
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
	c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, "ask", "LOG", "--input-file", file)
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
		"no assignee":         {`{"title":"t"}`, []string{"--private"}, "--assignee"},
		"blank assignee":      {`{"title":"t"}`, []string{"--private", "--assignee", " "}, "--assignee"},
		"two assignees":       {`{"title":"t"}`, []string{"--private", "--assignee", "u1,u2"}, "one"},
		"two spaced":          {`{"title":"t"}`, []string{"--private", "--assignee", "u1 u2"}, "one"},
		"deciders in file":    {`{"title":"t","deciders":["u1"]}`, []string{"--private", "--assignee", "u2"}, "deciders"},
		"empty deciders":      {`{"title":"t","deciders":[]}`, []string{"--private", "--assignee", "u2"}, "deciders"},
		"file private no as":  {`{"title":"t","private":true,"assignee":"u1,u2"}`, nil, "one"},
		"file blank assignee": {`{"title":"t","private":true,"assignee":" "}`, nil, "--assignee"},
	} {
		t.Run(name, func(t *testing.T) {
			c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, append([]string{"ask", "LOG", "--input-file", askFileWith4732(t, tc.file)}, tc.args...)...)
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
			errOut, err := runQuestionErr(t, map[string]string{"AskQuestion": body}, "ask", "LOG", "--input-file", askFile4731(t), "--private", "--assignee", "u2")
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

// The served server refuses a private ask that names the App (QUESTION_INVALID at /private: it names the App's shared log with
// logRef), so the CLI refuses the pair before any call, whether --private comes from the flag or the file (QA, cli#4811).
func TestAskPrivateWithAppRefusedBeforeAnyCall4732(t *testing.T) {
	for name, tc := range map[string]struct {
		file string
		args []string
	}{
		"flag": {`{"title":"t"}`, []string{"--private", "--assignee", "u2"}},
		"file": {`{"title":"t","private":true,"assignee":"u2"}`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, append([]string{"ask", "--app", "A", "--input-file", askFileWith4732(t, tc.file)}, tc.args...)...)
			if err == nil || exitCodeFor(err) != exitcode.Usage || len(c.ops) != 0 {
				t.Fatalf("want a usage refusal and no call: %v %v", err, c.ops)
			}
			if !strings.Contains(err.Error(), "--app") || !strings.Contains(err.Error(), "<log>") {
				t.Errorf("the refusal names --app and the log to give instead: %v", err)
			}
		})
	}
}

// The flag wins over the file, as for every other field: --private=false sends false and is not judged as a private ask.
func TestAskPrivateFlagOverridesFile4732(t *testing.T) {
	c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, "ask", "--app", "A", "--input-file", askFileWith4732(t, `{"title":"t","private":true}`), "--private=false")
	if err != nil {
		t.Fatal(err)
	}
	if in := questionOnlyOp(t, c, "AskQuestion")["input"].(map[string]any); in["private"] != false {
		t.Errorf("private = %v, want false", in["private"])
	}
}

// A node the server might hand back is never shown: the fixture carries one, and neither form prints it.
func TestQuestionNeverShowsANode4732(t *testing.T) {
	priv := strings.Replace(questionJSON, `"code":"QA",`, `"code":"QA","private":true,"node":{"id":"SECRET-NODE-ID","urn":"hrn:node:SECRET-NODE-URN"},`, 1)
	for _, extra := range [][]string{nil, {"--json"}} {
		_, out, err := runQuestion(t, map[string]string{"Question": `{"data":{"question":` + priv + `}}`}, append(extra, "get", "QA", "--log", "LOG")...)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "SECRET-NODE") {
			t.Errorf("a node was printed (%v): %q", extra, out)
		}
		if !strings.Contains(out, "Private: yes") && !strings.Contains(out, `"private": true`) {
			t.Errorf("get shows private (%v): %q", extra, out)
		}
	}
}

// questionFieldsTopLevel returns the field names the QuestionFields fragment selects directly on Question (not inside a
// nested selection), read from an operation's text.
func questionFieldsTopLevel(t *testing.T, op string) []string {
	t.Helper()
	const head = "fragment QuestionFields on Question {"
	i := strings.Index(op, head)
	if i < 0 {
		t.Fatalf("operation has no QuestionFields fragment: %.80q", op)
	}
	var fields []string
	depth, tok := 1, strings.Builder{}
	flush := func() {
		if tok.Len() > 0 && depth == 1 {
			fields = append(fields, tok.String())
		}
		tok.Reset()
	}
	for _, r := range op[i+len(head):] {
		switch r {
		case '{':
			flush()
			depth++
		case '}':
			flush()
			depth--
		case ' ', '\n', '\t', '\r', ',':
			flush()
		default:
			tok.WriteRune(r)
		}
		if depth == 0 {
			return fields
		}
	}
	t.Fatal("QuestionFields fragment is not closed")
	return nil
}

// The decode in TestQuestionNeverShowsANode4732 drops a `node` the response carries, so it cannot fail on the property: the
// property is that the request never asks for Question.node. Read it off the operation text every ask/get/list sends.
func TestQuestionFieldsFragmentNeverSelectsNode4818(t *testing.T) {
	ops := map[string]string{
		"AskQuestion": gen.AskQuestion_Operation, "Question": gen.Question_Operation, "Questions": gen.Questions_Operation,
		"AmendQuestion": gen.AmendQuestion_Operation, "AnswerQuestion": gen.AnswerQuestion_Operation,
		"RetractQuestionAnswer": gen.RetractQuestionAnswer_Operation, "WithdrawQuestion": gen.WithdrawQuestion_Operation,
		"QuestionsSearch": gen.QuestionsSearch_Operation,
	}
	for name, op := range ops {
		fields := questionFieldsTopLevel(t, op)
		if len(fields) < 10 || !slices.Contains(fields, "private") {
			t.Errorf("%s: the scan read too little of the fragment to vouch for it: %v", name, fields)
		}
		if slices.Contains(fields, "node") {
			t.Errorf("%s: QuestionFields selects Question.node, which a private question must never show (cli#4732)", name)
		}
	}
}

// checkPrivateAsk judges only a true private: an explicit --private=false (or "private": false in the file) is a public ask,
// so deciders are legal beside it and nothing is refused.
func TestAskExplicitPrivateFalseWithDecidersIsNotRefused4818(t *testing.T) {
	for name, args := range map[string][]string{
		"flag": {"--private=false"},
		"file": nil,
	} {
		t.Run(name, func(t *testing.T) {
			body := `{"title":"t","deciders":["u1"]}`
			if name == "file" {
				body = `{"title":"t","private":false,"deciders":["u1"]}`
			}
			c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, append([]string{"ask", "LOG", "--input-file", askFileWith4732(t, body)}, args...)...)
			if err != nil {
				t.Fatalf("private=false with deciders must not be refused: %v", err)
			}
			in := questionOnlyOp(t, c, "AskQuestion")["input"].(map[string]any)
			if in["private"] != false || in["deciders"] == nil {
				t.Errorf("input must carry private=false and the deciders: %v", in)
			}
		})
	}
}
