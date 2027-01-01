package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4731 (amalit-server#9675, #9706): `question ask --app <App>` asks in the log at "questions" in the App's shared memory,
// as an alternative to naming a log. Exactly one of the two; the CLI refuses both and neither before any call.

func askFile4731(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "ask.json")
	if err := os.WriteFile(file, []byte(`{"title":"Pick a database"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

const askOK4731 = `{"data":{"askQuestion":` + questionJSON + `}}`

func TestAskByAppSendsAppRefAndOmitsLogRef4731(t *testing.T) {
	c, out, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, "ask", "--app", "hrn:app:acme.com:ops", "--input-file", askFile4731(t))
	if err != nil {
		t.Fatal(err)
	}
	v := questionOnlyOp(t, c, "AskQuestion")
	if v["appRef"] != "hrn:app:acme.com:ops" {
		t.Errorf("appRef = %v", v["appRef"])
	}
	if _, sent := v["logRef"]; sent {
		t.Errorf("logRef is omitted with --app, never null: %v", v)
	}
	if !strings.Contains(out, "✓ asked") {
		t.Errorf("out = %q", out)
	}
}

func TestAskByLogOmitsAppRef4731(t *testing.T) {
	c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, "ask", "LOG", "--input-file", askFile4731(t))
	if err != nil {
		t.Fatal(err)
	}
	v := questionOnlyOp(t, c, "AskQuestion")
	if v["logRef"] != "LOG" {
		t.Errorf("logRef = %v", v["logRef"])
	}
	if _, sent := v["appRef"]; sent {
		t.Errorf("appRef is omitted with a log: %v", v)
	}
}

func TestAskNeedsExactlyOneOfLogAndApp4731(t *testing.T) {
	for name, args := range map[string][]string{
		"both":    {"ask", "LOG", "--app", "A", "--input-file", askFile4731(t)},
		"neither": {"ask", "--input-file", askFile4731(t)},
		"blank":   {"ask", "--app", " ", "--input-file", askFile4731(t)},
	} {
		t.Run(name, func(t *testing.T) {
			c, _, err := runQuestion(t, map[string]string{"AskQuestion": askOK4731}, args...)
			if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("err = %v, want a usage refusal", err)
			}
			if len(c.ops) != 0 {
				t.Errorf("a call was made: %v", c.ops)
			}
			if !strings.Contains(err.Error(), "--app") {
				t.Errorf("the refusal names the choice: %v", err)
			}
		})
	}
}

// The new refusals: the server's sentence is shown as worded, each with the next step the CLI can name, and an exit.
func TestAskByAppNewRefusals4731(t *testing.T) {
	for name, c := range map[string]struct {
		code, message, hint string
		exit                int
	}{
		"no deciders": {"QUESTION_NO_DECIDERS", "The App has no deciders.", "amalit question deciders set", exitcode.Conflict},
		"ambiguous":   {"QUESTION_LOG_AMBIGUOUS", "The App has other logs: Decisions (decisions), Ops (ops).", "amalit question ask <log>", exitcode.Usage},
		"no shared":   {"QUESTION_APP_NO_SHARED_MEMORY", "The App has no shared memory.", "ask a manager of the App", exitcode.Conflict},
	} {
		t.Run(name, func(t *testing.T) {
			body := `{"data":{"askQuestion":null},"errors":[{"message":` + jsonStr1525(c.message) + `,"path":["askQuestion"],"extensions":{"code":"` + c.code + `"}}]}`
			errOut, err := runQuestionErr(t, map[string]string{"AskQuestion": body}, "ask", "--app", "A", "--input-file", askFile4731(t))
			if err == nil {
				t.Fatal("no error")
			}
			text := errOut + "\n" + err.Error()
			if !strings.Contains(text, c.message) {
				t.Errorf("the server's sentence is shown as worded: %q", text)
			}
			if !strings.Contains(text, c.hint) {
				t.Errorf("no hint %q in %q", c.hint, text)
			}
			// The sentence ends at its own full stop: the hint is a sentence of its own, never joined with ";" (cli#4731 UX).
			if strings.Contains(text, ".;") || !strings.Contains(text, c.message+"\nNext: ") {
				t.Errorf("the hint must follow the sentence on its own line: %q", text)
			}
			if got := exitCodeFor(err); got != c.exit {
				t.Errorf("exit = %d, want %d", got, c.exit)
			}
		})
	}
}
