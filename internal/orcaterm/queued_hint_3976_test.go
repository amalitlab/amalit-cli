package orcaterm

import "testing"

// cli#3976: Claude Code draws a message queued behind the turn as the hint "Press up to edit queued messages" in the
// prompt box. The composer reader holds it like a draft (a queued message is a person's text waiting to go, so a
// self-reset must not run over it), and it does so ON PURPOSE: ShowsQueuedHint names it, ReadComposer judges it before
// the generic draft rule, and these tests fail if a change reads it as an empty box. The screens are built from the
// issue's description of Claude Code 2.1.348, not captured from a live session.
var claudeQueuedHintScreen = []string{"⏺ Working on it.", "✽ Bunning… (5m 55s · ↓ 1.2k tokens)", rule, "❯ Press up to edit queued messages", rule, claudeHint}

func TestShowsQueuedHint3976(t *testing.T) {
	typed := func(text string) []string {
		return []string{"⏺ Working on it.", rule, "❯ " + text, rule, claudeHint}
	}
	for name, c := range map[string]struct {
		sc     *Screen
		family string
		want   bool
	}{
		"the hint in the box":                      {&Screen{Source: SourceScreen, Tail: claudeQueuedHintScreen}, "claude", true},
		"the hint with a no-break space":           {&Screen{Source: SourceScreen, Tail: typed("Press\u00a0up to edit queued messages")}, "claude", true},
		"the hint as the screen's draft":           {&Screen{Source: SourceScreen, Tail: claudeBusyEmpty, Draft: "Press up to edit queued messages"}, "claude", true},
		"the draft with a no-break space":          {&Screen{Source: SourceScreen, Tail: claudeBusyEmpty, Draft: "Press up to edit\u00a0queued messages"}, "claude", true},
		"the hint with typing after it is a draft": {&Screen{Source: SourceScreen, Tail: typed("Press up to edit queued messages and more")}, "claude", false},
		"typed text that merely mentions it":       {&Screen{Source: SourceScreen, Tail: typed("why does it say Press up to edit queued messages")}, "claude", false},
		"an empty box":                             {&Screen{Source: SourceScreen, Tail: claudeIdle}, "claude", false},
		"an ordinary draft":                        {&Screen{Source: SourceScreen, Tail: typed("fix the flaky test")}, "claude", false},
		"another agent's box is not read for it":   {&Screen{Source: SourceScreen, Tail: codexWith("Press up to edit queued messages")}, "codex", false},
		"an unusable screen":                       {&Screen{Source: SourceScreen}, "claude", false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := ShowsQueuedHint(c.sc, c.family); got != c.want {
				t.Errorf("ShowsQueuedHint = %v, want %v", got, c.want)
			}
		})
	}
}

// The reading itself is unchanged: a draft, never empty, never an unknown screen, and it carries no leftover text.
func TestQueuedHintHoldsLikeADraft3976(t *testing.T) {
	for name, sc := range map[string]*Screen{
		"in the box":   {Source: SourceScreen, Tail: claudeQueuedHintScreen},
		"as the draft": {Source: SourceScreen, Tail: claudeBusyEmpty, Draft: "Press up to edit queued messages"},
	} {
		t.Run(name, func(t *testing.T) {
			state, leftover := ReadComposer(sc, "claude", "[hadron chat")
			if state != ComposerDraft || leftover != "" {
				t.Errorf("want draft with no leftover, got %q %q", state, leftover)
			}
		})
	}
	if state, _ := ReadComposer(&Screen{Source: SourceScreen, Tail: claudeQueuedHintScreen}, "claude"); state == ComposerEmpty {
		t.Error("a queued message must never read as an empty box")
	}
}
