package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/config"
)

// cli#4385: pins and small fixes from the #4382 review.

// run4385 runs one command in the config home the caller already seeded and returns stdout, stderr and the error.
func run4385(t *testing.T, argv ...string) (string, string, error) {
	t.Helper()
	home := os.Getenv("XDG_CONFIG_HOME")
	f, out, errOut := testFactoryTTY(t, "")
	t.Setenv("XDG_CONFIG_HOME", home)
	root := NewRootCmd(f)
	root.SetArgs(argv)
	err := root.Execute()
	return out.String(), errOut.String(), err
}

const secretServer4385 = "https://user:s3cr3t@c.example.com/path?token=abc"

// SECURITY F1, UX F1: a context whose server carries userinfo and a query prints neither in list, show or add, as text
// or --json, and the list column is the same readable string as show.
func TestContextCommandsNeverPrintServerCredentials4385(t *testing.T) {
	testFactory(t)
	if _, _, err := run4385(t, "context", "add", "sec", "--server", secretServer4385); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{
		{"context", "list"}, {"context", "list", "--json"},
		{"context", "show", "sec"}, {"context", "show", "sec", "--json"},
		{"context", "add", "sec", "--org", "acme.com"}, {"context", "add", "sec", "--org", "acme.com", "--json"},
	} {
		out, errOut, err := run4385(t, argv...)
		if err != nil {
			t.Fatalf("%v: %v", argv, err)
		}
		for _, secret := range []string{"s3cr3t", "token=abc", "user:"} {
			if strings.Contains(out+errOut, secret) {
				t.Errorf("%v printed %q:\n%s", argv, secret, out)
			}
		}
		if strings.Contains(out, "%20") || strings.Contains(out, "%28") {
			t.Errorf("%v printed the redaction note percent-encoded:\n%s", argv, out)
		}
	}
	list, _, _ := run4385(t, "context", "list")
	show, _, _ := run4385(t, "context", "show", "sec")
	if !strings.Contains(list, "https://c.example.com/path (with a query or fragment)") || !strings.Contains(show, "https://c.example.com/path (with a query or fragment)") {
		t.Errorf("list and show must print the same readable redaction\nlist:\n%s\nshow:\n%s", list, show)
	}
}

// SECURITY F2: context add refuses a server that is not an http(s) URL with a host, and writes nothing.
func TestContextAddRefusesAServerWithoutAHost4385(t *testing.T) {
	for _, bad := range []string{"ftp://srv.example.com", "srv.example.com", "https://", "not a url"} {
		testFactory(t)
		_, _, err := run4385(t, "context", "add", "x", "--server", bad)
		if err == nil || exitCodeFor(err) != 2 {
			t.Errorf("--server %q: err = %v (exit %d), want a usage refusal", bad, err, exitCodeFor(err))
		}
		c, _ := config.Load()
		if _, ok := c.Contexts()["x"]; ok {
			t.Errorf("--server %q left a context behind", bad)
		}
	}
}

// BLIND F10: context add is all-or-nothing and an explicit empty value clears a key.
func TestContextAddClearsAKeyWithAnEmptyValue4385(t *testing.T) {
	testFactory(t)
	if _, _, err := run4385(t, "context", "add", "t", "--server", "https://a.example.com", "--scope", "s1", "--org", "o1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run4385(t, "context", "add", "t", "--scope", ""); err != nil {
		t.Fatal(err)
	}
	if got := contextValue4383(t, "t", "scope"); got != "" {
		t.Errorf("--scope \"\" left scope = %q", got)
	}
	if got := contextValue4383(t, "t", "org"); got != "o1" {
		t.Errorf("a flag not given changed org to %q", got)
	}
	// A bad value in any flag leaves the context exactly as it was (nothing half written).
	if _, _, err := run4385(t, "context", "add", "t", "--org", "o2", "--app", "not an app"); err == nil {
		t.Fatal("a bad --app was accepted")
	}
	if got := contextValue4383(t, "t", "org"); got != "o1" {
		t.Errorf("a refused add still wrote org = %q", got)
	}
}

// LOCAL F3: context unset clears one setting of a context.
func TestContextUnsetClearsOneSetting4385(t *testing.T) {
	testFactory(t)
	if _, _, err := run4385(t, "context", "add", "t", "--server", "https://a.example.com", "--org", "o1", "--scope", "s1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run4385(t, "context", "unset", "t", "org"); err != nil {
		t.Fatal(err)
	}
	if contextValue4383(t, "t", "org") != "" || contextValue4383(t, "t", "scope") != "s1" || contextValue4383(t, "t", "server") != "https://a.example.com" {
		t.Errorf("unset changed more than org: %v", configFile4383(t)["contexts"])
	}
	for _, argv := range [][]string{{"context", "unset", "t", "nonsense"}, {"context", "unset", "ghost", "org"}, {"context", "unset", "t"}} {
		if _, _, err := run4385(t, argv...); err == nil || exitCodeFor(err) != 2 {
			t.Errorf("%v: err = %v (exit %d), want a usage refusal", argv, err, exitCodeFor(err))
		}
	}
}

// UX F2: a setter's success line says which context received the write, and says nothing about one when none is active.
func TestSetterSuccessLinesNameTheContext4385(t *testing.T) {
	setters := [][]string{
		{"config", "set", "memory", "hrn:mem:acme.com:kb"}, {"app", "set-active", "hrn:app:acme.com:eng-team"},
		{"memory", "set-active", "hrn:mem:acme.com:kb"}, {"spec", "use", "hrn:mem:acme.com:specs"},
		{"org", "use", "--no-verify", "acme.com"}, {"scope", "use", "--no-verify", "research"},
	}
	for _, argv := range setters {
		testFactory(t)
		seedContexts4383(t, "team")
		out, _, err := run4385(t, argv...)
		if err != nil {
			t.Fatalf("%v: %v", argv, err)
		}
		if !strings.Contains(out, "context team") {
			t.Errorf("%v under context team did not name it:\n%s", argv, out)
		}
		testFactory(t)
		seedContexts4383(t, "")
		out, _, err = run4385(t, argv...)
		if err != nil {
			t.Fatalf("%v: %v", argv, err)
		}
		if strings.Contains(out, "context") {
			t.Errorf("%v with no context mentioned one:\n%s", argv, out)
		}
	}
}

// UX F4, F2: a stale AMALIT_CONTEXT is said on stderr by `context list` (exit 0), and `context show`/`use` name the
// unknown context with the same usage exit as every other refusal.
func TestStaleContextIsOneMistakeOneMessage4385(t *testing.T) {
	testFactory(t)
	seedContexts4383(t, "")
	t.Setenv(config.EnvContext, "gone")
	out, errOut, err := run4385(t, "context", "list")
	if err != nil {
		t.Fatalf("context list: %v", err)
	}
	if !strings.Contains(errOut, "does not exist") || !strings.Contains(errOut, "known: team, us") {
		t.Errorf("list said nothing about the stale AMALIT_CONTEXT on stderr: %q (stdout %q)", errOut, out)
	}
	t.Setenv(config.EnvContext, "")
	for _, argv := range [][]string{{"context", "show", "nope"}, {"context", "use", "nope"}} {
		_, _, err := run4385(t, argv...)
		if err == nil || exitCodeFor(err) != 2 || !strings.Contains(err.Error(), "team, us") {
			t.Errorf("%v: err = %v (exit %d), want exit 2 naming the known contexts", argv, err, exitCodeFor(err))
		}
	}
}

// Help says what the code does: the host rule holds while a context is active; a read under --server does not show a
// value just written; a server URL with credentials is stored as given.
func TestContextHelpStatesTheHostRuleAndTheStoredServer4385(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		want []string
	}{
		{[]string{"context", "--help"}, []string{"while a context is active", "context unset"}},
		{[]string{"context", "add", "--help"}, []string{"stored as given", "only what is printed is redacted"}},
		{[]string{"config", "set", "--help"}, []string{"--server naming another host"}},
	} {
		testFactory(t)
		out, _, err := run4385(t, tc.argv...)
		if err != nil {
			t.Fatalf("%v: %v", tc.argv, err)
		}
		for _, w := range tc.want {
			if !strings.Contains(strings.ToLower(strings.Join(strings.Fields(out), " ")), strings.ToLower(w)) {
				t.Errorf("%v help lacks %q", tc.argv, w)
			}
		}
	}
}

// BLIND F1: the "(in context X)" note appears only for a key a context can hold: skills.installPrompt and context are
// machine-wide, and `config set context` changes the selection itself.
func TestContextNoteOnlyOnKeysAContextHolds4385(t *testing.T) {
	for _, argv := range [][]string{{"config", "set", "skills.installPrompt", "false"}, {"config", "set", "context", "us"}} {
		testFactory(t)
		seedContexts4383(t, "team")
		out, _, err := run4385(t, argv...)
		if err != nil {
			t.Fatalf("%v: %v", argv, err)
		}
		if strings.Contains(out, "in context") {
			t.Errorf("%v wrongly says where it wrote:\n%s", argv, out)
		}
	}
}

// BLIND F2: unset of the server is refused while the context holds settings that belong to it, and allowed once it holds
// nothing else.
func TestContextUnsetServerIsRefusedWhileOtherSettingsRemain4385(t *testing.T) {
	testFactory(t)
	if _, _, err := run4385(t, "context", "add", "t", "--server", "https://a.example.com", "--org", "o1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run4385(t, "context", "unset", "t", "server"); err == nil || exitCodeFor(err) != 2 {
		t.Fatalf("unset server with other settings: err = %v (exit %d), want a usage refusal", err, exitCodeFor(err))
	}
	if contextValue4383(t, "t", "server") == "" {
		t.Fatal("the refused unset removed the server")
	}
	if _, _, err := run4385(t, "context", "unset", "t", "org"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run4385(t, "context", "unset", "t", "server"); err != nil {
		t.Errorf("unset server of a context that holds nothing else was refused: %v", err)
	}
}
