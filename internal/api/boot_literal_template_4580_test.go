package api

import (
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4580 (amalit-server#9052, cor:dmo:150:03, Proposed): the boot-prompt compile refuses an include of a literal node
// (record, chat message, run-written) whose text holds template syntax, at the includer's tag. It is a refusal about the
// content the caller wrote or included: exit Usage, in the CLI's words, naming the tag's position.

const literalTemplate4580 = "BOOT_PROMPT_INCLUDE_LITERAL_TEMPLATE"

func literalTemplateErr4580(position any) error {
	ext := map[string]any{"code": literalTemplate4580}
	if position != nil {
		ext["position"] = position
	}
	return gqlerror.List{{Message: "server words that must not be the only explanation", Extensions: ext}}
}

func TestLiteralTemplateRefusalExitsUsageNamingThePosition4580(t *testing.T) {
	for name, pos := range map[string]any{
		"decoded JSON numbers": map[string]any{"line": float64(3), "column": float64(7)},
		"integers":             map[string]any{"line": 3, "column": 7},
	} {
		t.Run(name, func(t *testing.T) {
			err := MapError(literalTemplateErr4580(pos))
			if got := exitcode.FromError(err); got != exitcode.Usage {
				t.Fatalf("exit = %d, want Usage (%d): %v", got, exitcode.Usage, err)
			}
			msg := err.Error()
			for _, want := range []string{"line 3, column 7", "literal node", "template syntax"} {
				if !strings.Contains(msg, want) {
					t.Errorf("message %q lacks %q", msg, want)
				}
			}
		})
	}
}

func TestLiteralTemplateRefusalWithoutAPositionStillSaysWhy4580(t *testing.T) {
	for name, pos := range map[string]any{
		"absent":    nil,
		"not a map": "3:7",
		"no column": map[string]any{"line": float64(3)},
		"not whole": map[string]any{"line": 3.5, "column": float64(7)},
		"zero":      map[string]any{"line": float64(0), "column": float64(0)},
	} {
		t.Run(name, func(t *testing.T) {
			err := MapError(literalTemplateErr4580(pos))
			if got := exitcode.FromError(err); got != exitcode.Usage {
				t.Fatalf("exit = %d, want Usage: %v", got, err)
			}
			msg := err.Error()
			if !strings.Contains(msg, "template syntax") || strings.Contains(msg, "line ") {
				t.Errorf("message %q: want the reason and no invented position", msg)
			}
		})
	}
}

func TestLiteralTemplateRefusalKeepsTheServerCode4580(t *testing.T) {
	raw := literalTemplateErr4580(map[string]any{"line": float64(1), "column": float64(1)})
	if got := ServerCodeOf(MapErrorKeepingCode(raw)); got != literalTemplate4580 {
		t.Fatalf("serverCode = %q, want %q", got, literalTemplate4580)
	}
	if err := MapError(raw); !strings.Contains(err.Error(), "boot prompt") {
		t.Errorf("message %q should say what was refused", err.Error())
	}
}
