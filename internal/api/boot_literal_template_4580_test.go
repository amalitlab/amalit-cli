package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4580 (amalit-server#9052, cor:agt:040:12, Decided: QAKF = refuse): the boot-prompt compile refuses an include of a
// literal node (record, chat message, run-written) whose text holds template syntax, at the includer's tag. It is a
// refusal about the content the caller wrote or included: exit Usage, in the CLI's words, naming the tag's position and
// both fixes (cli#4586): take the braces out of the included text, or leave the include out.

// bothFixes4586 are the two things the message says to do, each as one plain phrase.
var bothFixes4586 = []string{"take the braces", "out of the included text", "leave the include out"}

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
			for _, want := range append([]string{"line 3, column 7", "literal node", "template syntax"}, bothFixes4586...) {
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
			for _, want := range bothFixes4586 {
				if !strings.Contains(msg, want) {
					t.Errorf("message %q lacks the fix %q", msg, want)
				}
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

// The code is read by the raw path and the memory-transfer blocker exit through codeForExtension, not only by MapError:
// each must give the sibling's Usage (LOCAL F1 on the PR).
func TestLiteralTemplateCodeExitsUsageOnEveryPath4580(t *testing.T) {
	if got := ExitCodeForExtension(literalTemplate4580); got != exitcode.Usage {
		t.Errorf("ExitCodeForExtension = %d, want Usage", got)
	}
	if got := ExitCodeForExtension("BOOT_PROMPT_INCLUDE_MALFORMED"); got != exitcode.Usage {
		t.Fatalf("the sibling moved: %d", got)
	}
	body := []byte(`{"errors":[{"message":"x","extensions":{"code":"` + literalTemplate4580 + `","position":{"line":1,"column":1}}}]}`)
	if got, ok := codeFromEnvelope(body); !ok || got != exitcode.Usage {
		t.Errorf("raw envelope exit = %d (%v), want Usage", got, ok)
	}
}

// wholeNumber's kinds, one by one (LOCAL F2, F3): each must be read, a fraction and a non-number refused.
func TestWholeNumberKinds4580(t *testing.T) {
	for name, tc := range map[string]struct {
		in   any
		want int
		ok   bool
	}{
		"int":              {3, 3, true},
		"int64":            {int64(4), 4, true},
		"float64":          {float64(5), 5, true},
		"json.Number":      {json.Number("6"), 6, true},
		"json.Number frac": {json.Number("6.5"), 0, false},
		"float64 frac":     {6.5, 0, false},
		"string":           {"7", 0, false},
		"nil":              {nil, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := wholeNumber(tc.in)
			if got != tc.want || ok != tc.ok {
				t.Errorf("wholeNumber(%#v) = %d, %v; want %d, %v", tc.in, got, ok, tc.want, tc.ok)
			}
		})
	}
}

// The position reaches the message through every numeric kind a decoder can give, and a refused kind gives none.
func TestLiteralTemplatePositionKinds4580(t *testing.T) {
	for name, pos := range map[string]any{
		"int64":       map[string]any{"line": int64(8), "column": int64(9)},
		"json.Number": map[string]any{"line": json.Number("8"), "column": json.Number("9")},
	} {
		t.Run(name, func(t *testing.T) {
			if msg := MapError(literalTemplateErr4580(pos)).Error(); !strings.Contains(msg, "line 8, column 9") {
				t.Errorf("message %q lacks the position", msg)
			}
		})
	}
	if msg := MapError(literalTemplateErr4580(map[string]any{"line": json.Number("2.5"), "column": json.Number("1")})).Error(); strings.Contains(msg, "line ") {
		t.Errorf("a fractional json.Number must give no position: %q", msg)
	}
}

// The old one-fix wording is gone: the message no longer says only "edit that node", and names no Proposed code.
func TestLiteralTemplateRefusalNoLongerOffersOnlyEditThatNode4586(t *testing.T) {
	msg := MapError(literalTemplateErr4580(map[string]any{"line": float64(3), "column": float64(7)})).Error()
	for _, gone := range []string{"edit that node", "drop the include", "Proposed"} {
		if strings.Contains(msg, gone) {
			t.Errorf("message %q still says %q", msg, gone)
		}
	}
	// The server's own sentence is never the explanation (it may change), and the code stays on --json.
	if strings.Contains(msg, "server words that must not be the only explanation") {
		t.Errorf("message %q repeats the server's sentence", msg)
	}
}
