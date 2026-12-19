package cmd

import (
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmd/agentic"
)

// cli#4122: the deferred polish of cli#4120's pending text and help. Wording only: no behaviour changes.

// A link the terminal must not print is read with --json, and the next step stays: open it in a browser and approve
// with your own passkey (Vera's delta 1).
func TestWithheldLinkPointsToJSONAndKeepsTheNextStep4122(t *testing.T) {
	const evil = "https://alpha.example/confirmations/x\u202eevil"
	answer := refusal3936("createUserApiKey", "PASSKEY_CONFIRMATION_REQUIRED", `,"requestId":"`+confirmID3936+`","ceremonyUrl":`+mustJSON2631(evil))
	_, _, err := runDoor3936(t, answer, "CreateUserApiKey", []string{"auth", "token", "create"}, false)
	if err == nil {
		t.Fatal("a refusal is expected")
	}
	text := err.Error()
	for _, want := range []string{"Read the link with --json", "open it in a browser", "your own passkey", "hadron never completes it"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}
	if strings.Contains(text, "Open the link in a browser") {
		t.Errorf("the text still tells the person to open a link it did not print: %q", text)
	}
}

// An id with no link is the server's defect, not a state the person can fix: nothing will happen, the request expires
// by itself, run the command again or report it. The CLI never builds the page address from the id (Vera's delta 2).
func TestBlankLinkSaysNothingWillHappen4122(t *testing.T) {
	for _, link := range []string{`""`, `null`, `"  "`} {
		answer := refusal3936("createUserApiKey", "PASSKEY_CONFIRMATION_REQUIRED", `,"requestId":"`+confirmID3936+`","ceremonyUrl":`+link)
		_, _, err := runDoor3936(t, answer, "CreateUserApiKey", []string{"auth", "token", "create"}, false)
		if err == nil {
			t.Fatalf("%s: a refusal is expected", link)
		}
		text := err.Error()
		for _, want := range []string{"request id: " + confirmID3936, "nothing will happen", "expires", "run the command again", "report"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: missing %q in %q", link, want, text)
			}
		}
		for _, bad := range []string{"/confirmations/", "http", "Open the link", "browser"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s: no address is built from the id and no link is offered: %q in %q", link, bad, text)
			}
		}
	}
}

// The help of the five commands says "where the server's passkey confirmation is on", never that production confirms:
// hadron-server#7225 is not deployed, so no sentence may claim it (the gate's item 4).
func TestPasskeyHelpMakesNoClaimAboutProduction4122(t *testing.T) {
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	for _, path := range [][]string{
		{"auth", "token", "create"}, {"user", "delete"}, {"org", "member", "add"}, {"org", "member", "set-role"}, {"org", "invite", "create"},
	} {
		c, _, err := root.Find(path)
		if err != nil || c == nil || c.Name() != path[len(path)-1] {
			t.Fatalf("%v: command not found: %v", path, err)
		}
		long := strings.Join(strings.Fields(c.Long), " ")
		if strings.Contains(strings.ToLower(long), "production") {
			t.Errorf("%v: the help says something about production: %q", path, long)
		}
		if !strings.Contains(long, "where the server's passkey confirmation is on") && !strings.Contains(long, "Where the server's passkey confirmation is on") {
			t.Errorf("%v: the help does not state the condition", path)
		}
	}
}

// The ci-token script cannot run unattended where the confirmation is on: the example says it works only where the
// server asks for none, and does not name the OAuth /token exchange as an unattended alternative (Vera's delta 3).
func TestTokenCreateExampleIsLabelled4122(t *testing.T) {
	f, _ := testFactory(t)
	c, _, err := NewRootCmd(f).Find([]string{"auth", "token", "create"})
	if err != nil || c == nil {
		t.Fatalf("not found: %v", err)
	}
	ex := c.Example
	i := strings.Index(ex, "bash -c")
	if i < 0 {
		t.Fatalf("the script example is gone: %q", ex)
	}
	before := ex[:i]
	if !strings.Contains(before, "only where the server asks for no passkey confirmation") || !strings.Contains(before, "exits 5") {
		t.Errorf("the script is not labelled before it starts: %q", before)
	}
	for _, text := range []string{c.Long, c.Example} {
		for _, bad := range []string{"/token", "OAuth"} {
			if strings.Contains(text, bad) {
				t.Errorf("the OAuth exchange is not offered as the unattended path: %q", bad)
			}
		}
	}
}

// The passkey-confirmed acts entry is its own section of agentic-usage.md, not a paragraph inside the hadron secret
// block (the gate's item 5), and it still appears exactly once.
func TestAgenticPasskeyActsHaveTheirOwnSection4122(t *testing.T) {
	doc := agentic.Doc()
	const heading = "\n## Passkey-confirmed acts (cli#3936)\n"
	i := strings.Index(doc, heading)
	if i < 0 {
		t.Fatal("no section heading for the passkey-confirmed acts")
	}
	rest := doc[i+len(heading):]
	end := strings.Index(rest, "\n## ")
	if end < 0 {
		t.Fatal("the section is not followed by another section")
	}
	body := rest[:end]
	if !strings.Contains(body, "PASSKEY_CONFIRMATION_REQUIRED") || !strings.Contains(body, "NEVER opens") {
		t.Errorf("the section lacks the entry: %q", body)
	}
	if strings.Count(doc, "passkey-confirmed acts (cli#3936") != 0 {
		t.Errorf("the old paragraph header is still in the secret block")
	}
	if n := strings.Count(doc, "PASSKEY_COOLING_OFF"); n != 1 {
		t.Errorf("the entry is stated once, found %d", n)
	}
}
