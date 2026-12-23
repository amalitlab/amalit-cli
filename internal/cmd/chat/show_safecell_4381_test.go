package chat

import (
	"bytes"
	"strings"
	"testing"
)

// writeShow neutralises the coordinates problem it prints. Today's coordinate
// errors never echo file bytes ("the value given is not shown"), so no command
// run reaches an escape on this line: the guard is defence in depth, and only a
// direct call can pin it (cli#4381).
func TestWriteShowNeutralisesTheUnresolvedProblem4381(t *testing.T) {
	problem := "bad \x1b[31mred"
	var buf bytes.Buffer
	writeShow(&buf, configShowDTO{Problem: &problem})
	out := buf.String()
	if !strings.Contains(out, "chat: unresolved — bad ") || !strings.Contains(out, "red") {
		t.Fatalf("unresolved line missing: %q", out)
	}
	if strings.ContainsRune(out, 0x1b) {
		t.Errorf("an escape reached the terminal: %q", out)
	}
}
