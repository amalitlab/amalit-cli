package org

import (
	"strings"
	"testing"
)

// cli#3922: hadron-server#2822 answers a taken root as a typed CONFLICT, which the CLI maps to exit 5 (internal/api/errors.go).
// `org create` and `org update` say so in their help, in the sentence that names the taken-root refusal.
func TestOrgTakenRootHelpNamesExit5_3922(t *testing.T) {
	for _, tc := range []struct{ name, long string }{
		{"org create", newCmdCreate(nil).Long},
		{"org update", newCmdUpdate(nil).Long},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flat := strings.Join(strings.Fields(tc.long), " ")
			i := strings.Index(flat, "already taken")
			if i < 0 {
				t.Fatalf("help does not name the taken-root refusal:\n%s", tc.long)
			}
			// Within the next 40 bytes: the exit code belongs to the refusal, not to some later sentence.
			window := flat[i:min(len(flat), i+40)]
			if !strings.Contains(window, "exit 5") {
				t.Fatalf("the taken-root refusal %q names no exit 5", window)
			}
		})
	}
}
