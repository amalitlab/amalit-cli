package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
)

// cli#4733 (amalit-server#9719, #9724; cor:aut:020:03): a person with no live passkey deletes their own account on the
// fresh portal sign-in alone and is never asked to register one. From the CLI a server >= 0.132.0 still answers
// FRESH_SIGN_IN_REQUIRED (a CLI token is never a fresh portal sign-in, cli#4489), so the help says what is asked of the person, not that the call deletes. A person with a passkey still confirms
// with it, and an administrator naming another user with no passkey of their own is still told to register one. The help
// and the contract say so; the sentences below are the ones amalit-docs#1373 uses, so the two do not drift.
const (
	noPasskeyOwn4733 = "A person with no passkey is not asked to register one to delete their own account: the recent sign-in is enough, and a person with a passkey still confirms with it."
	adminNoKey4733   = "With no passkey registered it says to register one first (exit 8) when you name another user with --user; deleting your own account asks no passkey of a person who has none."
)

func flat4733(s string) string { return strings.Join(strings.Fields(s), " ") }

func TestUserDeleteHelpSaysAPersonWithNoPasskeyDeletesWithoutOne4733(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"user", "delete", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	h := flat4733(out.String())
	for _, want := range []string{noPasskeyOwn4733, adminNoKey4733} {
		if !strings.Contains(h, want) {
			t.Errorf("user delete --help lacks %q:\n%s", want, h)
		}
	}
	// The old sentence made no exception for a person with none: it said the command "says to register one first" for
	// everyone. It must not stand unqualified (the qualified one above continues with "when you name another user").
	if strings.Contains(h, "With no passkey registered it says to register one first (exit 8); a") {
		t.Error("the unqualified 'with no passkey registered it says to register one first' is still in the help")
	}
}

func TestAgenticUsageSaysAPersonWithNoPasskeyDeletesWithoutOne4733(t *testing.T) {
	doc := flat4733(agentic.Doc())
	for _, want := range []string{
		// the staged-acts paragraph: the exception, and what still registers
		"except `user delete` of your own account by a person with no live passkey, which the server neither stages nor asks a passkey for (from the CLI it still answers FRESH_SIGN_IN_REQUIRED, below; amalit-server#9724)",
		"(not for `user delete` of your own account: a person with no passkey is asked for none; `--user` by an administrator with none still is)",
		// the user delete line
		"a person with no passkey is asked to register none to delete it, a person with a passkey still confirms with it",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("agentic-usage.md lacks %q", want)
		}
	}
}
