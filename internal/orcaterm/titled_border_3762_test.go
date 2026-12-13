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

// cli#3762: Claude Code prints a session title inside the composer's top
// border (testdata/titled-border-3762), so the box had one plain rule and an
// idle terminal read locked (unrecognized).

func titledScreen(t *testing.T, name string) *Screen {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "titled-border-3762", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	sc := NewClient(func(context.Context, []string) Result { return Result{Stdout: string(b)} }).ReadScreen(context.Background(), "h")
	if sc == nil {
		t.Fatalf("%s: unreadable capture", name)
	}
	return sc
}

// promptAt is the index of the capture's composer prompt line.
func promptAt(t *testing.T, tail []string) int {
	t.Helper()
	for i := len(tail) - 1; i > 0; i-- {
		if strings.HasPrefix(tail[i], "❯") {
			return i
		}
	}
	t.Fatal("no prompt line")
	return 0
}

var titledCaptures = []string{"title-fills-line", "title-at-right-end"}

func TestTitledBorderReadsIdle3762(t *testing.T) {
	for _, name := range titledCaptures {
		t.Run(name, func(t *testing.T) {
			sc := titledScreen(t, name)
			got := Classify(agent("claude"), sc, now)
			if got.Status != ts.Idle || got.Prompt != ts.PromptEmpty || got.Reason != "" {
				t.Fatalf("got %s/%s/%q (%s), want idle/empty", got.Status, got.Prompt, got.Reason, got.Detail)
			}
			if state, _ := ReadComposer(sc, "claude"); state != ComposerEmpty {
				t.Fatalf("composer %q, want empty", state)
			}
			if family := ScreenAgentFamily(sc); family != "claude" {
				t.Fatalf("family %q", family)
			}
		})
	}
}

// Text in the prompt, a numbered menu and a running turn still hold the push.
func TestTitledBorderStillHolds3762(t *testing.T) {
	for _, name := range titledCaptures {
		sc := titledScreen(t, name)
		at := promptAt(t, sc.Tail)
		with := func(line int, text string) *Screen {
			c := *sc
			c.Tail = slices.Clone(sc.Tail)
			c.Tail[line] = text
			return &c
		}
		typed := with(at, "❯ half typed")
		if got := Classify(agent("claude"), typed, now); got.Status != ts.Locked || got.Prompt != ts.PromptNotEmpty {
			t.Errorf("%s typed text: %s/%s/%q", name, got.Status, got.Prompt, got.Reason)
		}
		draft := *sc
		draft.Draft = "half typed"
		if got := Classify(agent("claude"), &draft, now); got.Status != ts.Locked || got.Prompt != ts.PromptNotEmpty {
			t.Errorf("%s Orca draft: %s/%s/%q", name, got.Status, got.Prompt, got.Reason)
		}
		menu := with(at, "❯ 1. Yes")
		if got := Classify(agent("claude"), menu, now); got.Status != ts.Locked || got.Prompt != ts.PromptMenu {
			t.Errorf("%s menu: %s/%s/%q", name, got.Status, got.Prompt, got.Reason)
		}
		// The line right above the border is the window the idle proof judges.
		busy := with(at-2, "✢ Noodling…")
		if live, _ := IdleProof(busy.Tail, "claude"); live != Busy {
			t.Errorf("%s running turn above the titled border: %s", name, live)
		}
	}
}

// A titled line is a border only as the top of the box: directly above the
// prompt, as wide as the plain closing rule below. Anything else reads as it
// did before. The title-filling shape starts with one space, where the plain
// rule rejects indented text (cli#3465).
func TestTitledBorderOnlyAsTheTopOfTheBox3762(t *testing.T) {
	const (
		width  = 40
		footer = "  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	)
	plain := strings.Repeat("─", width)
	fills := " " + strings.Repeat("a", width-3) + " ─"
	right := strings.Repeat("─", width-len([]rune(" a title ─"))) + " a title ─"
	done := "✻ Cogitated for 1m 3s"
	for name, tail := range map[string][]string{
		"control: title fills the line":   {done, fills, "❯", plain, footer},
		"control: title at the right end": {done, right, "❯", plain, footer},
	} {
		if !PromptLineIsEmpty(tail, "claude") {
			t.Errorf("%s: not read empty", name)
		}
	}
	for name, tail := range map[string][]string{
		"indented two columns":          {done, "  " + strings.Repeat("a", width-4) + " ─", "❯", plain, footer},
		"a line between it and prompt":  {done, fills, "some text", "❯", plain, footer},
		"no closing rule":               {done, fills, "❯", footer},
		"titled closing rule":           {done, plain, "❯", right, footer},
		"titled on both sides":          {done, right, "❯", right, footer},
		"narrower than the closing":     {done, " " + strings.Repeat("a", width-4) + " ─", "❯", plain, footer},
		"wider than the closing":        {done, "──" + right, "❯", plain, footer},
		"no rule character at the end":  {done, strings.TrimSuffix(fills, "─") + "x", "❯", plain, footer},
		"no space before the last rule": {done, strings.Replace(fills, " ─", "a─", 1), "❯", plain, footer},
		"rule run against the title":    {done, "───" + strings.Repeat("a", width-5) + " ─", "❯", plain, footer},
		"prompt is not under it":        {done, fills, "❯quoted", plain, footer},
		"titled line higher up":         {done, fills, "❯", "  quoted", plain, "❯", "  text", footer},
	} {
		if PromptLineIsEmpty(tail, "claude") {
			t.Errorf("%s: read empty", name)
		}
	}
	// The same line anywhere else is no border: transcript above a plain
	// composer box, above the box's own previous rule, or not directly over
	// the prompt.
	for name, c := range map[string]struct {
		tail []string
		want []int
	}{
		"above a plain composer box":  {[]string{done, fills, "❯", plain, done, plain, "❯", plain, footer}, []int{3, 5, 7}},
		"before the previous rule":    {[]string{done, fills, "❯", plain, "text", plain, footer}, []int{3, 5}},
		"not directly over a prompt":  {[]string{done, fills, "text", "❯", plain, footer}, []int{4}},
		"the box's top, as a control": {[]string{done, fills, "❯", plain, footer}, []int{1, 3}},
	} {
		if got := ruleIndexes(c.tail); !slices.Equal(got, c.want) {
			t.Errorf("%s: rules %v, want %v", name, got, c.want)
		}
	}
}
