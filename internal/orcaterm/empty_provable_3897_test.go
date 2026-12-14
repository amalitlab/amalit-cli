package orcaterm

import (
	"slices"
	"testing"
)

// cli#3897: a captured draft screen proves empty once its text is gone, and one
// whose footer the empty proof refuses does not, whatever the draft says.
func TestEmptyProvable3897(t *testing.T) {
	for _, tc := range []struct{ name, family string }{
		{"c02-draft", "claude"}, {"c09-multiline", "claude"}, {"x02-draft", "codex"}, {"x04-ml", "codex"},
		{"c30-restart", "claude"}, {"x21-done", "codex"},
	} {
		sc := scratchScreen(t, tc.name)
		before := slices.Clone(sc.Tail)
		if !EmptyProvable(sc, tc.family) {
			t.Errorf("%s: not provable", tc.name)
		}
		if !slices.Equal(before, sc.Tail) {
			t.Errorf("%s: the screen was changed", tc.name)
		}
		last := len(sc.Tail) - 1
		switch tc.family {
		case "claude":
			sc.Tail[last] = "  ? for shortcuts"
		case "codex":
			sc.Tail = append(sc.Tail, "  an unrecognized row")
		}
		if EmptyProvable(sc, tc.family) {
			t.Errorf("%s with an unrecognized footer: provable", tc.name)
		}
	}
	// Text the box still shows is what the clear removes.
	rule := "────────────────────"
	sc := &Screen{Source: SourceScreen, Draft: "one two", Tail: []string{rule, "❯ one", "  two", rule, "  ⏵⏵ auto mode on (shift+tab to cycle)"}}
	before := slices.Clone(sc.Tail)
	if !EmptyProvable(sc, "claude") {
		t.Error("a box showing its text is not provable")
	}
	if !slices.Equal(before, sc.Tail) {
		t.Error("a box showing its text was changed")
	}
	for _, family := range []string{"claude", "codex", ""} {
		if EmptyProvable(&Screen{Source: SourceScreen, Tail: []string{"$ "}}, family) {
			t.Errorf("a shell prompt is provable for %q", family)
		}
	}
	if EmptyProvable(nil, "claude") {
		t.Error("no screen is provable")
	}
}
