package orcaterm

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func tryHintScreen(t *testing.T, name string) *Screen {
	t.Helper()
	b, err := os.ReadFile("testdata/try-hint-3852/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct {
			Terminal struct {
				Source, Draft string
				Tail          []string
			}
		}
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	s := r.Result.Terminal
	return &Screen{Source: s.Source, Tail: s.Tail, Draft: s.Draft}
}

// cli#3852: a fresh Claude session's dim example is not typed text. The three
// captures are the gate's two permission modes, one with the chrome that left
// the idle proof unknown.
func TestTryHintIsAnEmptyIdleComposer3852(t *testing.T) {
	now := time.Now()
	for _, name := range []string{"hint-bypass", "hint-accept", "hint-accept-warning", "hint-after-erase"} {
		t.Run(name, func(t *testing.T) {
			sc := tryHintScreen(t, name)
			if got, _ := ReadComposer(sc, "claude"); got != ComposerEmpty {
				t.Errorf("ReadComposer = %q, want empty", got)
			}
			if got, left := ReadComposerAt(sc, "claude", now); got != ComposerEmpty || left != "" {
				t.Errorf("ReadComposerAt = %q %q, want empty", got, left)
			}
			if got, _ := IdleProofAt(sc, "claude", now); got != Idle {
				t.Errorf("IdleProofAt = %q, want idle", got)
			}
			obs := Classify(Terminal{Connected: true, Writable: true}, sc, now)
			if obs.Status != "idle" || obs.Prompt != "empty" {
				t.Errorf("Classify = %s/%s/%s, want idle/empty", obs.Status, obs.Prompt, obs.Reason)
			}
		})
	}
}

// Typed text stays held. Orca blanks it in the tail and reports it as the
// draft, the hint's own words included.
func TestTypedTextIsNotTheTryHint3852(t *testing.T) {
	now := time.Now()
	for _, name := range []string{"typed-hint-words", "typed-multiline"} {
		t.Run(name, func(t *testing.T) {
			if got, _ := ReadComposerAt(tryHintScreen(t, name), "claude", now); got != ComposerDraft {
				t.Errorf("ReadComposerAt = %q, want draft", got)
			}
		})
	}
}

// Each variant changes one thing about the captured hint screen, and none is
// the hint any more: an empty draft alone proves nothing.
func TestNearTryHintStaysHeld3852(t *testing.T) {
	now := time.Now()
	base := tryHintScreen(t, "hint-accept-warning")
	box := slices.IndexFunc(base.Tail, func(l string) bool { return strings.HasPrefix(l, "❯") })
	if box < 0 {
		t.Fatal("no composer line in the fixture")
	}
	line := base.Tail[box]
	edit := func(f func(tail []string) []string) *Screen {
		return &Screen{Source: base.Source, Tail: f(slices.Clone(base.Tail))}
	}
	row := func(s string) *Screen {
		return edit(func(tail []string) []string { tail[box] = s; return tail })
	}
	cases := map[string]*Screen{
		"a typed line":          row("❯ please rebase the branch"),
		"Try without quotes":    row("❯ Try the other branch"),
		"text after the hint":   row(line + " and push"),
		"text before the hint":  row("❯ please " + strings.TrimPrefix(line, "❯ ")),
		"a draft over the hint": {Source: base.Source, Tail: base.Tail, Draft: "x"},
		"a second box line":     edit(func(tail []string) []string { return slices.Insert(tail, box+1, "  and push") }),
		"no mode footer":        edit(func(tail []string) []string { return tail[:box+2] }),
	}
	for name, sc := range cases {
		t.Run(name, func(t *testing.T) {
			if got, _ := ReadComposerAt(sc, "claude", now); got == ComposerEmpty {
				t.Error("ReadComposerAt = empty, want it held")
			}
			// The fixture's warning line keeps the plain proof unknown, so idle
			// here could only be the hint's.
			if got, _ := IdleProofAt(sc, "claude", now); got == Idle {
				t.Error("IdleProofAt = idle, want the plain reading")
			}
		})
	}
}

// Codex 0.174.0's fresh composer shows the placeholder already known; it has no
// example hint of its own.
func TestFreshCodexComposerIsEmpty3852(t *testing.T) {
	sc := tryHintScreen(t, "codex-fresh")
	if got, _ := ReadComposer(sc, "codex"); got != ComposerEmpty {
		t.Errorf("ReadComposer = %q, want empty", got)
	}
	// The hint's idle reading is Claude's alone: this screen's splash art
	// leaves Codex's proof unknown, and this change does not move it.
	if got, _ := IdleProofAt(sc, "codex", time.Now()); got != Unknown {
		t.Errorf("IdleProofAt = %q, want unknown", got)
	}
}

// A running turn above the box wins over the hint.
func TestTryHintDoesNotHideARunningTurn3852(t *testing.T) {
	sc := tryHintScreen(t, "hint-accept-warning")
	box := slices.IndexFunc(sc.Tail, func(l string) bool { return strings.HasPrefix(l, "❯") })
	if box < 1 {
		t.Fatal("no composer line in the fixture")
	}
	sc.Tail = slices.Insert(sc.Tail, box-1, "✻ Working… (12s · esc to interrupt)")
	if got, _ := IdleProofAt(sc, "claude", time.Now()); got != Busy {
		t.Errorf("IdleProofAt = %q, want busy", got)
	}
}
