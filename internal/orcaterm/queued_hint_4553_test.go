package orcaterm

import (
	"encoding/json"
	"os"
	"testing"
)

// cli#4553: pins the follow-ups of cli#4549 (the queued-message hint, cli#3976), tests and a fixture only.

func queuedHintCapture4553(t *testing.T) *Screen {
	t.Helper()
	b, err := os.ReadFile("testdata/queued-hint-4553/queued-hint.json")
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

// Item 1: a real Claude Code 2.1.358 screen (testdata/queued-hint-4553/README.md), kept as a fixture. The screen is a
// snapshot: it pins how the reader reads what that version drew, and a re-capture on a Claude Code upgrade is the notice.
func TestACapturedClaudeCodeQueuedHintScreenHoldsLikeADraft4553(t *testing.T) {
	sc := queuedHintCapture4553(t)
	if sc.Source != SourceScreen || sc.Draft != claudeQueuedHint {
		t.Fatalf("the capture is a screen whose draft is the hint: source %q draft %q", sc.Source, sc.Draft)
	}
	if !ShowsQueuedHint(sc, "claude") {
		t.Fatal("the captured hint is read as the queued-message hint")
	}
	for name, prefixes := range map[string][]string{"no prefix": nil, "a deliverer's prefix": {"[hadron chat"}, "a prefix that starts with the hint": {"Press up"}} {
		t.Run(name, func(t *testing.T) {
			state, leftover := ReadComposer(sc, "claude", prefixes...)
			if state != ComposerDraft || leftover != "" {
				t.Errorf("a queued message holds like a draft with no leftover, got %v %q", state, leftover)
			}
		})
	}
	if state, _ := ReadComposer(sc, "claude"); state == ComposerEmpty {
		t.Error("a queued message must never read as an empty box")
	}
}

// Item 2: the hint is judged before the own-prefix rule. A prefix that starts with the hint's words must not turn it into
// the deliverer's own text (ComposerOwn would let a self-reset type over a queued message). Removing the early return in
// ReadComposer turns this red, in the box and as the draft.
func TestAnOwnPrefixThatStartsWithTheHintDoesNotMakeItTheDeliverersOwn4553(t *testing.T) {
	for name, sc := range map[string]*Screen{
		"in the box":   {Source: SourceScreen, Tail: claudeQueuedHintScreen},
		"as the draft": {Source: SourceScreen, Tail: claudeBusyEmpty, Draft: claudeQueuedHint},
	} {
		t.Run(name, func(t *testing.T) {
			state, leftover := ReadComposer(sc, "claude", "Press up")
			if state != ComposerDraft || leftover != "" {
				t.Errorf("want draft with no leftover, got %v %q", state, leftover)
			}
		})
	}
}

// Item 3: on the draft path the hint is matched whole, not as a prefix: a draft that merely starts with it is typed text.
func TestADraftThatOnlyStartsWithTheHintIsNotTheHint4553(t *testing.T) {
	sc := &Screen{Source: SourceScreen, Tail: claudeBusyEmpty, Draft: "Press up to edit queued messages and more"}
	if ShowsQueuedHint(sc, "claude") {
		t.Error("a draft that starts with the hint and goes on is not the hint")
	}
	if state, _ := ReadComposer(sc, "claude"); state != ComposerDraft {
		t.Errorf("it is still a draft, got %v", state)
	}
}

// Item 4: Claude Code 2.1.358 draws a no-break space after the prompt glyph, so the glyph is read the same with it as with
// a plain space. This line has the no-break space and no plain space after the glyph.
func TestTheHintAfterAPromptGlyphWithANoBreakSpaceIsStillTheHint4553(t *testing.T) {
	tail := []string{"⏺ Working on it.", rule, "❯\u00a0" + claudeQueuedHint, rule, claudeHint}
	sc := &Screen{Source: SourceScreen, Tail: tail}
	if !ShowsQueuedHint(sc, "claude") {
		t.Error("the hint after a glyph and a no-break space is the hint")
	}
	if state, leftover := ReadComposer(sc, "claude", "Press up"); state != ComposerDraft || leftover != "" {
		t.Errorf("want draft with no leftover, got %v %q", state, leftover)
	}
	typed := &Screen{Source: SourceScreen, Tail: []string{"⏺ Working on it.", rule, "❯\u00a0fix the flaky test", rule, claudeHint}}
	if ShowsQueuedHint(typed, "claude") {
		t.Error("typed text after the glyph and a no-break space is not the hint")
	}
}
