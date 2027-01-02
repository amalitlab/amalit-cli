package team

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cli#4578: the narrower check is for `reset-context` ONLY. Every other caller that types or clears keeps today's check.
// The behaviour of each is pinned where its engine lives (internal/cmd/orca: a step that is not Narrow reads what it read
// before, and `orca terminal context reset` keeps the full check; internal/orcaterm: the same screens through Classify,
// ReadComposer and the queued-hint reader). This pins the wiring: only the reset-context files name the narrow reader
// or ask a step to be Narrow, so `team push`, chat delivery and `orca terminal ...` cannot have been switched over.
func TestOnlyResetContextUsesTheNarrowCheck4578(t *testing.T) {
	allowed := map[string]bool{
		"internal/orcaterm/reset_read.go":             true,
		"internal/cmd/orca/type_at_prompt.go":         true, // the engine: defines Narrow
		"internal/cmd/orca/reset_input.go":            true,
		"internal/cmd/team/reset_context_clear.go":    true,
		"internal/cmd/team/reset_context_terminal.go": true,
		"internal/cmd/team/reset_context_mac.go":      true, // reset-context's own finder for a terminal app (cli#4431)
	}
	root := filepath.Join("..", "..", "..")
	var bad []string
	_ = filepath.WalkDir(filepath.Join(root, "internal"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		b, _ := os.ReadFile(p)
		for _, tok := range []string{"ReadForReset(", "ReadWorkerResetInput", "Narrow: true", "Narrow:", ".Narrow = true"} {
			if strings.Contains(string(b), tok) && !allowed[rel] {
				bad = append(bad, rel+" uses "+tok)
			}
		}
		return nil
	})
	if len(bad) > 0 {
		t.Fatalf("the narrow check is reset-context's alone; these files reach for it: %v", bad)
	}
}
