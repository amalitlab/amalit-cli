package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4731 (amalit-server#9675, #9706): `question ask --app <App>` asks in the App's own log, and the first ask makes the log.
// Exactly one of <log> and --app is given; asking with a log is unchanged.

func askFile4731(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "ask.json")
	if err := os.WriteFile(file, []byte(`{"title":"Pick a database"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

const askedOK4731 = `{"data":{"askQuestion":` + questionJSON + `}}`

// askRefusal4731 is the answer of a server that refuses the ask with one coded error at the mutation field, the extensions beside it.
func askRefusal4731(code, message, extensions string) string {
	ext := `"code":"` + code + `"`
	if extensions != "" {
		ext += "," + extensions
	}
	return `{"data":{"askQuestion":null},"errors":[{"message":` + jsonStr1525(message) + `,"path":["askQuestion"],"extensions":{` + ext + `}}]}`
}

func TestAskByAppSendsAppRefAndNoLogRef4731(t *testing.T) {
	c, out, err := runQuestion(t, map[string]string{"AskQuestion": askedOK4731}, "ask", "--app", "hrn:app:acme.com:ops", "--input-file", askFile4731(t))
	if err != nil {
		t.Fatal(err)
	}
	v := questionOnlyOp(t, c, "AskQuestion")
	if v["appRef"] != "hrn:app:acme.com:ops" {
		t.Errorf("appRef = %v, want the App as given", v["appRef"])
	}
	if _, sent := v["logRef"]; sent {
		t.Errorf("logRef is omitted when asking by App (the server refuses both): %v", v)
	}
	if !strings.Contains(out, "asked") {
		t.Errorf("the ask prints as before: %q", out)
	}
}

func TestAskWithALogIsUnchanged4731(t *testing.T) {
	c, _, err := runQuestion(t, map[string]string{"AskQuestion": askedOK4731}, "ask", "hrn:node:acme.com:eng:questions", "--input-file", askFile4731(t))
	if err != nil {
		t.Fatal(err)
	}
	v := questionOnlyOp(t, c, "AskQuestion")
	if v["logRef"] != "hrn:node:acme.com:eng:questions" {
		t.Errorf("logRef = %v", v["logRef"])
	}
	if _, sent := v["appRef"]; sent {
		t.Errorf("appRef is omitted when a log is named: %v", v)
	}
}

func TestAskRefusesBothOrNeitherOfLogAndAppBeforeCalling4731(t *testing.T) {
	file := askFile4731(t)
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"both":           {[]string{"ask", "LOG", "--app", "APP", "--input-file", file}, "not both"},
		"neither":        {[]string{"ask", "--input-file", file}, "give a <log> or --app <app>"},
		"empty --app":    {[]string{"ask", "--app", " ", "--input-file", file}, "the app reference is empty"},
		"--app is empty": {[]string{"ask", "--app", "", "--input-file", file}, "the app reference is empty"},
	} {
		t.Run(name, func(t *testing.T) {
			calls, _, err := runQuestion(t, map[string]string{"AskQuestion": askedOK4731}, c.args...)
			if err == nil {
				t.Fatal("no error")
			}
			if exitCodeFor(err) != exitcode.Usage {
				t.Errorf("exit = %d, want %d: %v", exitCodeFor(err), exitcode.Usage, err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q lacks %q", err, c.want)
			}
			if len(calls.ops) != 0 {
				t.Errorf("nothing is called: %v", calls.ops)
			}
		})
	}
}

// The three refusals of an ask by App. The server's sentence is shown as worded (it names GraphQL arguments a person at a
// terminal does not have), and a line after it says what to run.
func TestAskByAppShowsTheThreeNewRefusalsWithAHint4731(t *testing.T) {
	const app = "hrn:app:acme.com:ops"
	for _, c := range []struct {
		code, message, ext string
		exit               int
		hint               []string
	}{
		{"QUESTION_NO_DECIDERS", "This App has no default deciders, and none could be chosen. Ask a manager of this App to choose them (setAppQuestionDeciders) before a question can be asked.", "",
			exitcode.Conflict, []string{"amalit question deciders set <app>", "--decider"}},
		{"QUESTION_LOG_AMBIGUOUS", `The App has no question log at "questions", but it has other logs: "Ops" (ops), "Infra" (infra). Name the one to ask in (logRef).`,
			`"logs":[{"loc":"ops","name":"Ops"},{"loc":"infra","name":"Infra"}]`,
			exitcode.Usage, []string{"amalit question log list --app <app>", "amalit question ask <log>"}},
		{"QUESTION_APP_NO_SHARED_MEMORY", "This App has no shared memory to hold its questions. Ask in an existing log with logRef, or ask a manager of the App to give it a shared memory.", "",
			exitcode.Conflict, []string{"amalit question log list --app <app>", "amalit question ask <log>"}},
	} {
		t.Run(c.code, func(t *testing.T) {
			text, err := runQuestionErr(t, map[string]string{"AskQuestion": askRefusal4731(c.code, c.message, c.ext)}, "ask", "--app", app, "--input-file", askFile4731(t))
			if err == nil {
				t.Fatal("no error")
			}
			all := text + "\n" + err.Error()
			if !strings.Contains(all, c.message) {
				t.Errorf("the server's sentence is shown as worded: %q", all)
			}
			for _, h := range c.hint {
				if !strings.Contains(all, h) {
					t.Errorf("the hint names %q: %q", h, all)
				}
			}
			if exitCodeFor(err) != c.exit {
				t.Errorf("exit = %d, want %d", exitCodeFor(err), c.exit)
			}
			var coded interface{ ServerCode() string }
			if !asServerCode4731(err, &coded) || coded.ServerCode() != c.code {
				t.Errorf("the --json envelope keeps serverCode %s", c.code)
			}
		})
	}
}

// The listed logs of QUESTION_LOG_AMBIGUOUS are printed by the CLI itself (one per line), not only inside the server's sentence,
// so that each can be copied into `question ask <log>`.
func TestAskByAppPrintsEachLogTheAmbiguityListsOnItsOwnLine4731(t *testing.T) {
	ext := `"logs":[{"loc":"ops","name":"Ops"},{"loc":"infra","name":"Infra"}]`
	text, err := runQuestionErr(t, map[string]string{"AskQuestion": askRefusal4731("QUESTION_LOG_AMBIGUOUS", `other logs: "Ops" (ops), "Infra" (infra)`, ext)},
		"ask", "--app", "hrn:app:acme.com:ops", "--input-file", askFile4731(t))
	if err == nil {
		t.Fatal("no error")
	}
	all := text + "\n" + err.Error()
	for _, line := range []string{"\n  Ops  (ops)", "\n  Infra  (infra)"} {
		if !strings.Contains(all, line) {
			t.Errorf("a line %q for each listed log: %q", line, all)
		}
	}
}

// A refusal that is not one of the three gets no hint of ours.
func TestAskByAppAddsNoHintToAnotherRefusal4731(t *testing.T) {
	msg := "A manager must move it or name a log."
	text, err := runQuestionErr(t, map[string]string{"AskQuestion": askRefusal4731("QUESTION_LOG_EXISTS", msg, "")}, "ask", "--app", "hrn:app:acme.com:ops", "--input-file", askFile4731(t))
	if err == nil {
		t.Fatal("no error")
	}
	if all := text + "\n" + err.Error(); strings.Contains(all, "amalit question") {
		t.Errorf("no hint of ours: %q", all)
	}
	if exitCodeFor(err) != exitcode.Conflict {
		t.Errorf("QUESTION_LOG_EXISTS keeps its exit: %d", exitCodeFor(err))
	}
}

// The unknown-outcome sentence tells the person how to look for a question asked by App: the log is not known to them.
func TestAskByAppReadBackNamesTheAppListing4731(t *testing.T) {
	body := `{"data":{"askQuestion":null},"errors":[{"message":"boom","path":["askQuestion"],"extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`
	text, err := runQuestionErr(t, map[string]string{"AskQuestion": body}, "ask", "--app", "hrn:app:acme.com:ops", "--input-file", askFile4731(t))
	if err == nil {
		t.Fatal("no error")
	}
	all := text + "\n" + err.Error()
	if !strings.Contains(all, "amalit question list --app <app> --json") {
		t.Errorf("read-back names the App's listing: %q", all)
	}
	if strings.Contains(all, "--log <log>") || strings.Contains(all, "hrn:app:acme.com:ops") {
		t.Errorf("no placeholder log, and never the ref typed (#2898): %q", all)
	}
}

func asServerCode4731(err error, into *interface{ ServerCode() string }) bool {
	for e := err; e != nil; {
		if c, ok := e.(interface{ ServerCode() string }); ok {
			*into = c
			return true
		}
		u, ok := e.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		e = u.Unwrap()
	}
	return false
}
