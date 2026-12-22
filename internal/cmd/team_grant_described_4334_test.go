package cmd

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// amalit-cli#4334: follow-ups of the act.described CLI (#4244). Every answer is a fake.

// runReader4334 is runStdin4244 over any reader, so a test can make standard
// input fail part way through.
func runReader4334(t *testing.T, responses map[string]string, stdin io.Reader, argv ...string) (*[]attnCall, string, error) {
	t.Helper()
	srv, calls := attnServer(t, responses)
	f, out := testFactory(t)
	f.IOStreams.In = stdin
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, argv...))
	err := root.Execute()
	return calls, out.String(), err
}

// runTTY4334 runs with standard input a terminal.
func runTTY4334(t *testing.T, responses map[string]string, argv ...string) (*[]attnCall, string, error) {
	t.Helper()
	srv, calls := attnServer(t, responses)
	f, out, _ := testFactoryTTY(t, "words typed on a terminal\n")
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"--server", srv.URL}, argv...))
	err := root.Execute()
	return calls, out.String(), err
}

func codeOf4334(t *testing.T, err error) int {
	t.Helper()
	var ee *exitcode.CodedError
	if err == nil || !errors.As(err, &ee) {
		t.Fatalf("err %v is not a coded error", err)
	}
	return ee.Code
}

type failingReader4334 struct{ read bool }

func (r *failingReader4334) Read(p []byte) (int, error) {
	if r.read {
		return 0, errors.New("input/output error")
	}
	r.read = true
	return copy(p, "some words"), nil
}

var createOK4334 = map[string]string{"TeamCreateGrant": `{"data":{"createGrant":` + described4244("x") + `}}`}

// `--act-file -` on a terminal is refused before anything is read or sent, for both verbs
// that take it, as `node create --content -` is (exit 2, the remedy named).
func TestDescribedActFileStdinOnATerminalIsRefused4334(t *testing.T) {
	for name, argv := range map[string][]string{
		"create":  createDescribed4244("--act-file", "-"),
		"request": requestDescribed4244("--act-file", "-"),
	} {
		t.Run(name, func(t *testing.T) {
			calls, out, err := runTTY4334(t, createOK4334, argv...)
			if got := codeOf4334(t, err); got != exitcode.Usage {
				t.Fatalf("exit %d (%v), want 2", got, err)
			}
			for _, want := range []string{"--act-file -", "interactive terminal", "--act-file <path>"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("message %q lacks %q", err, want)
				}
			}
			if len(*calls) != 0 || out != "" {
				t.Fatalf("sent %v printed %q", *calls, out)
			}
		})
	}
	t.Run("a pipe is still read", func(t *testing.T) {
		calls, _, err := runStdin4244(t, createOK4334, "words", createDescribed4244("--act-file", "-")...)
		if err != nil || len(*calls) != 1 {
			t.Fatalf("err %v calls %d", err, len(*calls))
		}
	})
}

// The bound on what --act-file reads: one byte past 1 MiB is refused (exit 2, nothing sent), one
// MiB exactly is read and sent for the server to judge; a directory is refused as an unreadable
// path (exit 2); an input that fails after it was opened is not the user's usage error (exit 1).
func TestDescribedActFileReadBounds4334(t *testing.T) {
	t.Run("1 MiB + 1 bytes on standard input", func(t *testing.T) {
		calls, out, err := runStdin4244(t, createOK4334, strings.Repeat("a", 1<<20+1), createDescribed4244("--act-file", "-")...)
		if got := codeOf4334(t, err); got != exitcode.Usage || !strings.Contains(err.Error(), "larger than") {
			t.Fatalf("exit %d (%v), want 2 with the bound named", got, err)
		}
		if len(*calls) != 0 || out != "" {
			t.Fatalf("sent %v printed %q", *calls, out)
		}
	})
	t.Run("1 MiB + 1 bytes in a file", func(t *testing.T) {
		calls, _, err := runStdin4244(t, createOK4334, "", createDescribed4244("--act-file", actFile4244(t, strings.Repeat("a", 1<<20+1)))...)
		if got := codeOf4334(t, err); got != exitcode.Usage || len(*calls) != 0 {
			t.Fatalf("exit %d (%v), calls %d", got, err, len(*calls))
		}
	})
	t.Run("exactly 1 MiB is sent", func(t *testing.T) {
		calls, _, err := runStdin4244(t, createOK4334, strings.Repeat("a", 1<<20), createDescribed4244("--act-file", "-")...)
		if err != nil || len(*calls) != 1 {
			t.Fatalf("err %v calls %d", err, len(*calls))
		}
	})
	t.Run("a directory", func(t *testing.T) {
		calls, _, err := runStdin4244(t, createOK4334, "", createDescribed4244("--act-file", t.TempDir())...)
		if got := codeOf4334(t, err); got != exitcode.Usage || !strings.Contains(err.Error(), "is a directory") {
			t.Fatalf("exit %d (%v), want 2, naming the directory", got, err)
		}
		if len(*calls) != 0 {
			t.Fatalf("sent %v", *calls)
		}
	})
	t.Run("a read that fails part way", func(t *testing.T) {
		calls, _, err := runReader4334(t, createOK4334, &failingReader4334{}, createDescribed4244("--act-file", "-")...)
		if got := codeOf4334(t, err); got != exitcode.Error || !strings.Contains(err.Error(), "input/output error") {
			t.Fatalf("exit %d (%v), want 1 and the cause", got, err)
		}
		if len(*calls) != 0 {
			t.Fatalf("sent %v", *calls)
		}
	})
}

// --values - is not standard input: it is refused, naming the flag, and nothing is sent.
func TestDescribedValuesDashIsRefusedByName4334(t *testing.T) {
	calls, _, err := runStdin4244(t, createOK4334, `{"act":"x"}`, createDescribed4244("--values", "-")...)
	if got := codeOf4334(t, err); got != exitcode.Usage || !strings.Contains(err.Error(), "--values") || strings.Contains(err.Error(), "--act-file") {
		t.Fatalf("exit %d (%v), want 2 about --values (not --act-file)", got, err)
	}
	if len(*calls) != 0 {
		t.Fatalf("sent %v", *calls)
	}
}

// The server's refusal reaches the user with its code and is exit 2.
func TestDescribedServerRefusalNamesTheCode4334(t *testing.T) {
	_, _, _, err := runManage1846(t, map[string]string{"TeamCreateGrant": gqlRefusal1846("GRANT_TERMS_INVALID")}, createDescribed4244("--act-file", actFile4244(t, "words"))...)
	if got := codeOf4334(t, err); got != exitcode.Usage || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("exit %d (%v), want 2 with the server's message", got, err)
	}
}

// An ordinary action prints no not-enforced note on any view that can print one.
func TestOrdinaryGrantHasNoNoteOnAnyView4334(t *testing.T) {
	worker := strings.Replace(describedWorker4244("w"), `"action":"act.described","values":{"act":"w"}`, `"action":"node.read","values":["one"]`, 1)
	manager := strings.Replace(described4244("w"), `"action":"act.described","values":{"act":"w"}`, `"action":"node.read","values":["one"]`, 1)
	if strings.Contains(worker, "act.described") || strings.Contains(manager, "act.described") {
		t.Fatal("the fixtures are still described grants")
	}
	for _, tc := range []struct {
		name string
		run  func(t *testing.T) (string, error)
	}{
		{"worker get", func(t *testing.T) (string, error) {
			_, out, err := runTeamTask(t, map[string]string{"TeamGrant": `{"data":{"grant":` + worker + `}}`}, "team", "grant", "get", "g1")
			return out, err
		}},
		{"worker list", func(t *testing.T) (string, error) {
			_, out, err := runTeamTask(t, map[string]string{"TeamGrants": `{"data":{"grants":{"items":[` + worker + `],"total":1}}}`}, "team", "grant", "list")
			return out, err
		}},
		{"app-list", func(t *testing.T) (string, error) {
			_, out, _, err := runManage1846(t, map[string]string{"TeamAppGrants": `{"data":{"appGrants":{"items":[` + manager + `],"total":1}}}`}, "team", "grant", "app-list", "acme.com:eng")
			return out, err
		}},
		{"create", func(t *testing.T) (string, error) {
			_, out, _, err := runManage1846(t, map[string]string{"TeamCreateGrant": `{"data":{"createGrant":` + manager + `}}`}, createArgs1846()...)
			return out, err
		}},
		{"revoke", func(t *testing.T) (string, error) {
			_, out, _, err := runManage1846(t, map[string]string{"TeamRevokeGrant": `{"data":{"revokeGrant":` + manager + `}}`}, "team", "grant", "revoke", "g1")
			return out, err
		}},
		{"withdraw", func(t *testing.T) (string, error) {
			_, out, _, err := runManage1846(t, map[string]string{"TeamWithdrawGrant": `{"data":{"withdrawGrant":` + manager + `}}`}, "team", "grant", "withdraw", "g1")
			return out, err
		}},
		{"request", func(t *testing.T) (string, error) {
			_, out, _, err := runManage1846(t, map[string]string{"TeamCreateGrant": `{"data":{"createGrant":` + worker + `}}`}, "team", "grant", "request", "--action", "node.read", "--values", `["one"]`, "--reason", "need it", "--holder-id", "wkr1")
			return out, err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tc.run(t)
			if err != nil || out == "" {
				t.Fatalf("err %v out %q", err, out)
			}
			if strings.Contains(out, notEnforced4244) || strings.Contains(out, "act.described") {
				t.Fatalf("an ordinary grant carries the described note: %q", out)
			}
		})
	}
}

// Every command that prints a grant says so in --help: the single-grant views print act.described
// words whole and followed by a note, the tables may cut them and are followed by one note.
func TestGrantHelpSaysWhatItDoesWithDescribedWords4334(t *testing.T) {
	const whole = "act.described words are printed whole and followed by a note"
	const table = "A table may cut act.described words and is followed by one note"
	// Where to read the whole words differs: 'get' is the worker-bound view of the worker's own
	// grants, so it is named on 'list' only; an App's grants are printed whole by create, revoke and
	// withdraw (amalit-cli#4341).
	const viaGet = "'get' prints them whole"
	const viaManagerVerbs = "'create', 'revoke' and 'withdraw' print a grant whole"
	for _, tc := range []struct {
		argv []string
		want []string
		not  []string
	}{
		{[]string{"team", "grant", "get", "--help"}, []string{whole}, []string{table}},
		{[]string{"team", "grant", "revoke", "--help"}, []string{whole}, []string{table}},
		{[]string{"team", "grant", "withdraw", "--help"}, []string{whole}, []string{table}},
		{[]string{"team", "grant", "list", "--help"}, []string{table, viaGet}, []string{whole, viaManagerVerbs}},
		{[]string{"team", "grant", "app-list", "--help"}, []string{table, viaManagerVerbs}, []string{whole, viaGet}},
	} {
		t.Run(strings.Join(tc.argv[:len(tc.argv)-1], " "), func(t *testing.T) {
			f, out := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(tc.argv)
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			help := strings.Join(strings.Fields(out.String()), " ")
			for _, w := range tc.want {
				if !strings.Contains(help, w) {
					t.Errorf("help lacks %q:\n%s", w, out.String())
				}
			}
			for _, n := range tc.not {
				if strings.Contains(help, n) {
					t.Errorf("help says %q, which is wrong for this command", n)
				}
			}
		})
	}
}
