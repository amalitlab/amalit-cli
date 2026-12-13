package orcaterm

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	ts "github.com/hadron-memory/hadron-cli/internal/terminalstatus"
)

// cli#3769: two more notice shapes Claude Code draws under the composer box
// (testdata/below-box-notices-3769) read idle terminals as locked.

func noticeScreen(t *testing.T, name string) *Screen {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "below-box-notices-3769", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	sc := NewClient(func(context.Context, []string) Result { return Result{Stdout: string(b)} }).ReadScreen(context.Background(), "h")
	if sc == nil {
		t.Fatalf("%s: unreadable capture", name)
	}
	return sc
}

var noticeCaptures = []string{"model-switch", "update-and-clear-rows"}

func TestBelowBoxNoticesReadIdle3769(t *testing.T) {
	for _, name := range noticeCaptures {
		t.Run(name, func(t *testing.T) {
			sc := noticeScreen(t, name)
			got := Classify(agent("claude"), sc, now)
			if got.Status != ts.Idle || got.Prompt != ts.PromptEmpty || got.Reason != "" {
				t.Fatalf("got %s/%s/%q (%s), want idle/empty", got.Status, got.Prompt, got.Reason, got.Detail)
			}
			if state, _ := ReadComposer(sc, "claude"); state != ComposerEmpty {
				t.Fatalf("composer %q, want empty", state)
			}
			if line := UnmatchedLine(sc.Tail, "claude"); line != "" {
				t.Fatalf("unmatched line %q", line)
			}
		})
	}
}

// Text in the prompt, a draft, a numbered menu, a running turn and any other
// line below the box still hold the push.
func TestBelowBoxNoticesStillHold3769(t *testing.T) {
	for _, name := range noticeCaptures {
		sc := noticeScreen(t, name)
		at := slices.IndexFunc(sc.Tail, func(l string) bool { return strings.HasPrefix(l, "❯") })
		if at < 2 {
			t.Fatalf("%s: no prompt row under a border", name)
		}
		with := func(line int, text string) *Screen {
			c := *sc
			c.Tail = slices.Clone(sc.Tail)
			c.Tail[line] = text
			return &c
		}
		if got := Classify(agent("claude"), with(at, "❯ half typed"), now); got.Status != ts.Locked || got.Prompt != ts.PromptNotEmpty {
			t.Errorf("%s typed text: %s/%s/%q", name, got.Status, got.Prompt, got.Reason)
		}
		draft := *sc
		draft.Draft = "half typed"
		if got := Classify(agent("claude"), &draft, now); got.Status != ts.Locked || got.Prompt != ts.PromptNotEmpty {
			t.Errorf("%s Orca draft: %s/%s/%q", name, got.Status, got.Prompt, got.Reason)
		}
		if got := Classify(agent("claude"), with(at, "❯ 1. Yes"), now); got.Status != ts.Locked || got.Prompt != ts.PromptMenu {
			t.Errorf("%s menu: %s/%s/%q", name, got.Status, got.Prompt, got.Reason)
		}
		// The line above the box's top rule is what the idle proof judges.
		if got := Classify(agent("claude"), with(at-2, "✢ Noodling…"), now); got.Status != ts.Busy {
			t.Errorf("%s running turn: %s/%s/%q", name, got.Status, got.Prompt, got.Reason)
		}
		extra := *sc
		extra.Tail = append(slices.Clone(sc.Tail), "  something else entirely")
		if got := Classify(agent("claude"), &extra, now); got.Status != ts.Locked || got.Reason != ts.Unrecognized {
			t.Errorf("%s unknown line below: %s/%s/%q", name, got.Status, got.Prompt, got.Reason)
		}
	}
}

// The shapes are closed: the captured words, a model named by one of Claude's
// family words and a version, and a token count in k or m. Beside the footer
// only the captured banner counts, after a captured mode and a column gap.
func TestBelowBoxNoticeShapesAreClosed3769(t *testing.T) {
	const footer = "⏵⏵ bypass permissions on (shift+tab to cycle)"
	read := func(below ...string) bool {
		return PromptLineIsEmpty(append([]string{"✻ Cogitated for 1m 3s", rule, "❯ ", rule}, below...), "claude")
	}
	switched := func(model string) string { return "  ⚠ switched to " + model + " after a flagged message · /model" }
	beside := func(f, notice string) string { return "  " + f + "                    " + notice }
	for name, below := range map[string][]string{
		"switch to Sonnet 5":           {switched("Sonnet 5"), "  " + footer},
		"switch to Opus 4.8":           {switched("Opus 4.8"), "  " + footer},
		"switch to Haiku 5.5":          {switched("Haiku 5.5"), "  " + footer},
		"switch to Fable 5.2":          {switched("Fable 5.2"), "  " + footer},
		"clear hint, whole thousands":  {"  " + footer, "  new task? /clear to save 128k tokens"},
		"clear hint, decimal":          {"  " + footer, "  new task? /clear to save 165.5k tokens"},
		"clear hint, millions":         {"  " + footer, "  new task? /clear to save 1.2m tokens"},
		"restart to apply, own row":    {"  " + footer, "  ✔ Update installed · /restart to apply"},
		"restart to apply, footer row": {beside(footer, "✔ Update installed · /restart to apply")},
		"auto mode, footer row":        {beside("⏵⏵ auto mode on (shift+tab to cycle)", "✔ Update installed · /restart to apply")},
	} {
		if !read(below...) {
			t.Errorf("%s: not read empty", name)
		}
	}
	for name, below := range map[string][]string{
		"another model family":           {switched("Gemini 2"), "  " + footer},
		"no model version":               {switched("Sonnet"), "  " + footer},
		"another switch reason":          {"  ⚠ switched to Sonnet 5 after an error · /model", "  " + footer},
		"switch line, more after":        {switched("Sonnet 5") + " now", "  " + footer},
		"two decimal places":             {"  " + footer, "  new task? /clear to save 1.25k tokens"},
		"bytes, not tokens":              {"  " + footer, "  new task? /clear to save 165.5k bytes"},
		"another footer-row notice":      {beside(footer, "✔ Login expired · /login")},
		"update words, more after":       {beside(footer, "✔ Update installed · /restart to apply now")},
		"notice not at the row's end":    {beside(footer, "✔ Update installed · /restart to apply · PR #1")},
		"one space before the notice":    {"  " + footer + " ✔ Update installed · /restart to apply"},
		"uncaptured mode beside it":      {beside("⏵⏵ arbitrary mode on (shift+tab to cycle)", "✔ Update installed · /restart to apply")},
		"footer without the hint":        {beside("⏵⏵ bypass permissions on", "✔ Update installed · /restart to apply")},
		"uncaptured banner beside it":    {beside(footer, "✔ Update installed · Restart to update")},
		"notice alone, then two footers": {beside(footer, "✔ Update installed · /restart to apply"), "  " + footer},
	} {
		if read(below...) {
			t.Errorf("%s: read empty", name)
		}
	}
}
