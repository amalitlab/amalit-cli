package cmd

import (
	"os"
	"strings"
	"testing"
)

// cli#4640 (the #4636 review): MEMORY_ENCRYPTED is a reason on a BAD_USER_INPUT answer, not an error code, and the
// help says so (exit 2); no help line runs long; the encrypt page keeps one person; and the agentic-usage
// memory-encrypt paragraph carries the same facts as the help.
func helpText4640(t *testing.T, args ...string) string {
	t.Helper()
	f, _ := testFactory(t)
	c, _, err := NewRootCmd(f).Find(args)
	if err != nil || c == nil {
		t.Fatalf("command %v not found: %v", args, err)
	}
	return c.Long
}

func TestMemoryEncryptedIsAReasonNotACode4640(t *testing.T) {
	for _, args := range [][]string{{"memory", "set"}, {"memory", "sync", "set-token"}} {
		flat := strings.Join(strings.Fields(helpText4640(t, args...)), " ")
		if !strings.Contains(flat, "reason MEMORY_ENCRYPTED (exit 2)") {
			t.Errorf("%v help does not say \"reason MEMORY_ENCRYPTED (exit 2)\":\n%s", args, flat)
		}
	}
}

func TestSetTokenHelpHasNoOverlongLine4640(t *testing.T) {
	for n, l := range strings.Split(helpText4640(t, "memory", "sync", "set-token"), "\n") {
		if len(l) > 100 {
			t.Errorf("set-token help line %d is %d characters (wrap at 100): %q", n+1, len(l), l)
		}
	}
}

func TestEncryptHelpKeepsOnePerson4640(t *testing.T) {
	if got := helpText4640(t, "memory", "encrypt"); strings.Contains(got, "signed in as yourself") {
		t.Errorf("encrypt help mixes persons (\"signed in as yourself\"):\n%s", got)
	}
}

func TestAgenticUsageMemoryEncryptParagraph4640(t *testing.T) {
	usage, err := os.ReadFile("agentic/agentic-usage.md")
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(string(usage)), " ")
	for _, want := range []string{
		"personal or private** memory to encrypted-at-rest",
		"never an App key, run, worker or bound session: FORBIDDEN, exit 8",
		"`MEMORY_HAS_SHARES`", "`MEMORY_HAS_GIT_MIRROR`", "`EncryptedMemoryNotShareableError`",
		"a reason on a BAD_USER_INPUT answer (exit 2), not a code: `MEMORY_ENCRYPTED`",
		"`PERSONAL_MEMORY_ENCRYPTED`",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("agentic-usage.md memory encrypt paragraph does not say %q", want)
		}
	}
}
