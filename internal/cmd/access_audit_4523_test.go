package cmd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4523: follow-ups to access audit (#4520), per Xenophon's CHECKED T1 and Vera's FIT (cor:acl:060:01).

// Item 1 (required by cor:acl:060:01): a resource the caller cannot open is an "unavailable" row and the audit still
// exits 0; FORBIDDEN, which refuses the whole audit, comes only for a resource the caller can open but may not audit
// the user on. The help and the agentic-usage contract must say exactly that, never "for any of the resources".
func TestAccessAuditHelpStatesTheExit8RuleExactly4523(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"access", "audit", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatalf("help: %v", err)
	}
	usage, err := os.ReadFile("agentic/agentic-usage.md")
	if err != nil {
		t.Fatal(err)
	}
	var auditLine, auditProse string
	for _, l := range strings.Split(string(usage), "\n") {
		if strings.HasPrefix(l, "amalit access audit ") {
			auditLine = l
		}
	}
	if i := strings.Index(string(usage), "- `access audit <resource>..."); i >= 0 {
		auditProse = string(usage)[i:]
		if j := strings.Index(auditProse[2:], "\n- "); j >= 0 {
			auditProse = auditProse[:j+2]
		}
	}
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for name, text := range map[string]string{"help": norm(out.String()), "contract line": auditLine, "contract prose": norm(auditProse)} {
		if text == "" {
			t.Fatalf("%s: not found", name)
		}
		if strings.Contains(text, "for any of the resources") {
			t.Errorf("%s still says the audit is refused \"for any of the resources\"", name)
		}
		if !strings.Contains(text, "can open but may not audit") {
			t.Errorf("%s does not say FORBIDDEN is only for a resource the caller can open but may not audit the user on", name)
		}
		if !strings.Contains(text, "exits 0") {
			t.Errorf("%s does not say an audit whose resources are all unavailable still exits 0", name)
		}
	}
}

// Item 5: the text table is for people; scripts read --json, where an unavailable entry is null (not the word
// "unavailable" in a ROLE column).
func TestAccessAuditHelpSendsScriptsToJSON4523(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"access", "audit", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatalf("help: %v", err)
	}
	if h := strings.Join(strings.Fields(out.String()), " "); !strings.Contains(h, "Scripts should read --json") {
		t.Errorf("the help does not send scripts to --json:\n%s", out.String())
	}
}

// Item 4: resources are echoed as given, trimmed: surrounding whitespace is dropped in what is sent and printed,
// and the help says so.
func TestAccessAuditResourcesAreAsGivenTrimmed4523(t *testing.T) {
	out, captured, err := audit4516Run(t, map[string]string{
		"Me":                audit4516Me,
		"EffectiveAccesses": `{"data":{"effectiveAccesses":[null]}}`,
	}, "  hrn:mem:acme.com:kb \t", "--json")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var got struct {
		Resources []string `json:"resources"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Resources) != 1 || got.Resources[0] != "hrn:mem:acme.com:kb" {
		t.Errorf("resources = %q (%v), want the trimmed ref", got.Resources, err)
	}
	if !strings.Contains(string(captured["EffectiveAccesses"]), `"resources":["hrn:mem:acme.com:kb"]`) {
		t.Errorf("sent %s, want the trimmed ref", captured["EffectiveAccesses"])
	}
	f, help := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"access", "audit", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatalf("help: %v", err)
	}
	if !strings.Contains(strings.Join(strings.Fields(help.String()), " "), "as given, trimmed") {
		t.Error(`the help does not say resources are echoed "as given, trimmed"`)
	}
}

// Item 2: an answer with MORE entries than resources is refused like a shorter one, and nothing is printed.
func TestAccessAuditRefusesAnOverLongAnswer4523(t *testing.T) {
	out, _, err := audit4516Run(t, map[string]string{
		"Me":                audit4516Me,
		"EffectiveAccesses": `{"data":{"effectiveAccesses":[null,null,null]}}`,
	}, "hrn:mem:acme.com:a", "hrn:mem:acme.com:b", "--json")
	if err == nil {
		t.Fatalf("a 3-entry answer to 2 resources was accepted: %s", out)
	}
	if strings.Contains(out, "accesses") {
		t.Errorf("an over-long answer printed results: %s", out)
	}
}

// Item 3: a ref with a scheme prefix but a malformed body passes the local check and is sent; the server decides.
// Both answers it can give are covered: a null entry prints exactly like any other unavailable resource, and a
// whole-call BAD_USER_INPUT is exit 2 with nothing printed. Neither tells malformed from absent or unopenable.
func TestAccessAuditSchemePrefixedMalformedRef4523(t *testing.T) {
	const bad = "hrn:mem:"
	out, captured, err := audit4516Run(t, map[string]string{
		"Me":                audit4516Me,
		"EffectiveAccesses": `{"data":{"effectiveAccesses":[null,null]}}`,
	}, bad, "hrn:mem:acme.com:absent")
	if err != nil {
		t.Fatalf("null answer: %v", err)
	}
	if !strings.Contains(string(captured["EffectiveAccesses"]), `"`+bad+`"`) {
		t.Errorf("the scheme-prefixed ref was not sent as is: %s", captured["EffectiveAccesses"])
	}
	var malformed, absent string
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "hrn:mem:acme.com:absent"):
			absent = line
		case strings.HasPrefix(line, bad):
			malformed = line
		}
	}
	if malformed == "" || absent == "" {
		t.Fatalf("a row is missing:\n%s", out)
	}
	cells := func(l string) string { return strings.Join(strings.Fields(l)[1:], " ") }
	if cells(malformed) != cells(absent) {
		t.Errorf("a malformed ref's null prints differently from an absent one:\n%q\n%q", malformed, absent)
	}

	out, _, err = audit4516Run(t, map[string]string{
		"Me":                audit4516Me,
		"EffectiveAccesses": `{"data":null,"errors":[{"message":"invalid resource reference","extensions":{"code":"BAD_USER_INPUT"}}]}`,
	}, bad, "hrn:mem:acme.com:kb", "--json")
	if code := exitCodeFor(err); code != exitcode.Usage {
		t.Errorf("whole-call BAD_USER_INPUT: exit %d (%v), want %d", code, err, exitcode.Usage)
	}
	if strings.Contains(out, "accesses") {
		t.Errorf("a refused call printed results: %s", out)
	}
}
