package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
)

// cli#4733 (amalit-server#9719, #9724; cor:aut:020:03): a person with no live passkey deletes their own account in the
// call, on the fresh portal sign-in alone, and is never asked to register one. A person with a passkey still confirms
// with it, and an administrator naming another user with no passkey of their own is still told to register one. The help
// and the contract say so; the sentences below are the ones amalit-docs#1373 uses, so the two do not drift.
const (
	noPasskeyOwn4733 = "With no passkey registered, your own account is deleted in the call on your recent portal sign-in alone: you are not asked to register one."
	withPasskey4733  = "With a passkey registered, and the server's passkey confirmation on, nothing is deleted in the call"
	adminNoKey4733   = "Naming another user with --user while you have no passkey of your own says to register one first (exit 8)."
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
	for _, want := range []string{noPasskeyOwn4733, withPasskey4733, adminNoKey4733} {
		if !strings.Contains(h, want) {
			t.Errorf("user delete --help lacks %q:\n%s", want, h)
		}
	}
	// The old sentence made no exception for a person with none: it said the command "says to register one first" for
	// everyone. It must not stand unqualified.
	if strings.Contains(h, "With no passkey registered it says to register one first (exit 8)") {
		t.Error("the unqualified 'with no passkey registered it says to register one first' is still in the help")
	}
}

func TestAgenticUsageSaysAPersonWithNoPasskeyDeletesWithoutOne4733(t *testing.T) {
	doc := flat4733(agentic.Doc())
	for _, want := range []string{
		// the staged-acts paragraph: the exception, and what still registers
		"except `user delete` of your own account by a person with no live passkey, which is deleted in the call and asks for none",
		"`PASSKEY_REGISTRATION_REQUIRED` (no passkey registered) exits **8** with \"Register a passkey ... first\" (never for `user delete` of your own account)",
		// the user delete line
		"a person with no passkey deletes their own account without registering one (no confirmation, no link, exit 0); a person with a passkey still confirms with it",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("agentic-usage.md lacks %q", want)
		}
	}
}
