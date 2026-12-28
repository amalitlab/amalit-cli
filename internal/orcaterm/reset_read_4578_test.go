package orcaterm

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// cli#4578 part 3: the narrow reading `team session reset-context` makes (ReadForReset). Every screen here is a real
// capture in testdata (Claude Code 2.1.303 to 2.1.358) or a real capture with rows put on it; the ones with rows put on
// them say so. Where a test says "still refuses" the gate (Xan, #4578) names it: draft, menu, question, dialog, plan
// mode, an unreadable terminal, a row below the box that is not a known footer.

type cap4578 struct {
	tail  []string
	draft string
}

func load4578(t *testing.T, path string) cap4578 {
	t.Helper()
	b, err := os.ReadFile("testdata/" + path)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct {
			Terminal struct {
				Tail  []string
				Draft string
			}
		}
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Result.Terminal.Tail) == 0 {
		t.Fatalf("%s: no tail", path)
	}
	return cap4578{tail: slices.Clone(r.Result.Terminal.Tail), draft: r.Result.Terminal.Draft}
}

func (c cap4578) screen() *Screen { return &Screen{Source: SourceScreen, Tail: c.tail, Draft: c.draft} }

func reading4578(c cap4578) ResetReading {
	_, r := ReadForReset(agent("claude"), c.screen(), now)
	return r
}

// boxTop is the index of the box's upper rule: the last rule but one.
func boxTop4578(t *testing.T, tail []string) int {
	t.Helper()
	var rules []int
	for i, l := range tail {
		if len(l) > 0 && []rune(l)[0] == '─' {
			rules = append(rules, i)
		}
	}
	if len(rules) < 2 {
		t.Fatalf("no box in %q", tail)
	}
	return rules[len(rules)-2]
}

// The captures that read EMPTY for a reset, including ones the full proof refuses.
func TestCapturesThatReadReadyForAReset4578(t *testing.T) {
	for _, path := range []string{
		"manual-mode-3863/manual-done.json", "manual-mode-3863/manual-fresh.json", "manual-mode-3863/manual-hint.json",
		"scratch-2026-10-18/c01-start.json", "scratch-2026-10-18/c18-after-enter-4.json",
		"below-box-notices-3769/model-switch.json", "below-box-notices-3769/update-and-clear-rows.json",
		"titled-border-3762/title-at-right-end.json", "try-hint-3852/hint-accept.json",
		// busy turns: a reset the agent asked for runs inside its own turn, so busy is never a refusal here
		"manual-mode-3863/manual-thinking.json", "scratch-2026-10-18/c18-after-enter-1.json",
		// the full proof reads these locked/unrecognized or unknown: the lines above the box are the reason
		"manual-mode-3863/manual-working.json", "manual-mode-3863/manual-after-erase.json", "manual-mode-3863/manual-cycled.json",
		"session-survey-3759/survey-above-empty-composer.json",
		// the queued-message hint alone in the box (real 2.1.358 capture): full proof = locked/not_empty
		"queued-hint-4553/queued-hint.json",
	} {
		t.Run(path, func(t *testing.T) {
			if got := reading4578(load4578(t, path)); got != ResetReady {
				t.Fatalf("narrow reading = %s, want ready", got)
			}
		})
	}
}

// Rows ABOVE the box, of any shape, never refuse. The rows are put on a real idle capture, above the box's upper rule.
func TestAnyRowAboveTheBoxDoesNotRefuse4578(t *testing.T) {
	rows := map[string]string{
		"tip":                       "  Tip: use /agents to manage subagents",
		"banner":                    "  Update available! Run: claude update",
		"mail notice":               "  ✉ You've got mail · a letter from the Claude Code team · /letter to open",
		"tool output":               "  ⎿  Read 214 lines from internal/orcaterm/screen.go",
		"waiting row":               "✻ Waiting for 1 background agent to finish",
		"completion naming a agent": "✻ Cooked for 3m 2s · 1 background agent still running",
		"a row nothing recognizes":  "§§ a shape no rule has ever seen §§",
		"unicode":                   "  ◆◇◆ ▒▒▒ ░░░ ¶",
	}
	base := load4578(t, "manual-mode-3863/manual-done.json")
	for name, row := range rows {
		t.Run(name, func(t *testing.T) {
			c := cap4578{tail: slices.Clone(base.tail)}
			top := boxTop4578(t, c.tail)
			c.tail = slices.Insert(c.tail, top, "", row, "")
			if got := reading4578(c); got != ResetReady {
				t.Fatalf("a %s above the box read %s, want ready", name, got)
			}
			// the control: the full proof's reading of the same screen is what used to refuse some of these
			if o := Classify(agent("claude"), c.screen(), now); o.Prompt != ts.PromptEmpty {
				t.Fatalf("control: the box reads %v, the rows above must not change that", o.Prompt)
			}
		})
	}
}

// Still refuses: a row BELOW the box that is not a known footer or notice (the gate's condition 2).
func TestARowBelowTheBoxThatIsNotAFooterStillRefuses4578(t *testing.T) {
	base := load4578(t, "manual-mode-3863/manual-done.json")
	for name, row := range map[string]string{
		"unknown row":      "  some row no footer rule knows",
		"a panel row":      "  ◯ general-purpose  Sleeping 150 seconds",
		"quoted footer":    "  ⏵⏵ not really a footer, just prose",
		"second box rule":  "────────────────────────────────────────",
		"agent list entry": "  ● main",
	} {
		t.Run(name, func(t *testing.T) {
			c := cap4578{tail: append(slices.Clone(base.tail), row)}
			if got := reading4578(c); got != ResetUnrecognized {
				t.Fatalf("a %s below the box read %s, want unrecognized", name, got)
			}
		})
	}
	// the real capture with a subagent panel under the box (#4566)
	if got := reading4578(load4578(t, "update-installed-4566/waiting-for-agent.json")); got != ResetUnrecognized {
		t.Fatalf("the captured subagent panel under the box read %s, want unrecognized", got)
	}
}

// Still refuses: text in the box.
func TestADraftStillRefuses4578(t *testing.T) {
	for _, path := range []string{
		"manual-mode-3863/manual-typed.json", "scratch-2026-10-18/c02-draft.json", "scratch-2026-10-18/c09-multiline.json",
		"try-hint-3852/typed-hint-words.json", "try-hint-3852/typed-multiline.json",
	} {
		t.Run(path, func(t *testing.T) {
			if got := reading4578(load4578(t, path)); got != ResetDraft {
				t.Fatalf("read %s, want draft", got)
			}
		})
	}
}

// The hole to close (the gate's condition 3): the queued hint is recognised by its drawn shape, and the hint beside typed
// text is a draft. The screens are the real 2.1.358 capture with the box or the screen's draft edited.
func TestTheQueuedHintIsReadByItsShapeAndTypedTextBesideItIsADraft4578(t *testing.T) {
	const hint = "Press up to edit queued messages"
	base := load4578(t, "queued-hint-4553/queued-hint.json")
	last := func(c cap4578) int { // the box's row: the `❯` between the last two rules
		return boxTop4578(t, c.tail) + 1
	}
	if base.draft != hint {
		t.Fatalf("the capture's draft is %q, want the hint", base.draft)
	}
	type variant struct {
		name  string
		edit  func(c *cap4578)
		want  ResetReading
		holds string
	}
	for _, v := range []variant{
		{"the capture as drawn", func(*cap4578) {}, ResetReady, ""},
		{"hint in the box text (older builds), screen draft empty", func(c *cap4578) { c.draft = ""; c.tail[last(*c)] = "❯ " + hint }, ResetReady, ""},
		{"box holds typed text, screen draft is the hint", func(c *cap4578) { c.tail[last(*c)] = "❯ please also fix the tests" }, ResetDraft, "typed text in the box"},
		{"box holds the hint AND typed text", func(c *cap4578) { c.draft = ""; c.tail[last(*c)] = "❯ " + hint + " and then do this" }, ResetDraft, "hint then text"},
		{"typed text then the hint, one line", func(c *cap4578) { c.draft = ""; c.tail[last(*c)] = "❯ do this first " + hint }, ResetDraft, "text then hint"},
		{"screen draft is the hint plus words", func(c *cap4578) { c.draft = hint + " now" }, ResetDraft, "draft longer than the hint"},
		{"box shows the hint, screen draft is typed words", func(c *cap4578) { c.draft = "fix the tests"; c.tail[last(*c)] = "❯ " + hint }, ResetDraft, "draft disagrees with the box"},
		{"screen draft is typed words, box blank", func(c *cap4578) { c.draft = "fix the tests" }, ResetDraft, "draft is text, box shows nothing"},
		{"hint in the draft, a second box row with text", func(c *cap4578) {
			i := last(*c)
			c.tail = slices.Insert(c.tail, i+1, "  and a second line of typed text")
		}, ResetDraft, "multi-line box"},
	} {
		t.Run(v.name, func(t *testing.T) {
			c := cap4578{tail: slices.Clone(base.tail), draft: base.draft}
			v.edit(&c)
			if got := reading4578(c); got != v.want {
				t.Fatalf("read %s, want %s", got, v.want)
			}
		})
	}
}

// Still refuses: a menu, a question, a dialog, plan mode.
func TestAMenuQuestionDialogOrPlanModeStillRefuses4578(t *testing.T) {
	for path, want := range map[string]ResetReading{
		"manual-mode-3863/permission.json":          ResetMenu,
		"scratch-2026-10-18/c20-askuser.json":       ResetMenu,
		"scratch-2026-10-18/c14-empty-esc-esc.json": ResetMenu,
		"manual-mode-3863/plan-mode.json":           ResetPlanMode,
	} {
		t.Run(path, func(t *testing.T) {
			if got := reading4578(load4578(t, path)); got != want {
				t.Fatalf("read %s, want %s", got, want)
			}
		})
	}
	// plan mode names itself even when the box is empty AND the rows above it are anything
	plan := load4578(t, "manual-mode-3863/plan-mode.json")
	plan.tail = slices.Insert(plan.tail, boxTop4578(t, plan.tail), "§§ unknown row §§")
	if got := reading4578(plan); got != ResetPlanMode {
		t.Fatalf("plan mode with an unknown row above read %s", got)
	}
}

// Still refuses: a terminal that is not an agent, cannot be read, or shows two agents.
func TestAnUnreadableTerminalStillRefuses4578(t *testing.T) {
	idle := load4578(t, "manual-mode-3863/manual-done.json")
	for name, tc := range map[string]struct {
		term Terminal
		sc   *Screen
		want ResetReading
	}{
		"not connected":      {Terminal{Connected: false, Writable: true}, idle.screen(), ResetNoAgent},
		"screen unavailable": {agent("claude"), &Screen{Source: SourceScreenUnavailable}, ResetNoScreen},
		"not writable":       {agentNotWritable2677(), idle.screen(), ResetUnrecognized},
		"no screen at all":   {agent("claude"), nil, ResetUnrecognized},
		"another agent":      {agent("gemini"), idle.screen(), ResetUnrecognized},
	} {
		t.Run(name, func(t *testing.T) {
			if _, got := ReadForReset(tc.term, tc.sc, now); got != tc.want {
				t.Fatalf("read %s, want %s", got, tc.want)
			}
		})
	}
	for _, path := range []string{"usage-limit-3090/wrap-after-date.json", "usage-limit-3090/wrap-before-reset.json"} {
		if got := reading4578(load4578(t, path)); got != ResetRateLimited {
			t.Fatalf("%s: read %s, want rate_limited", path, got)
		}
	}
	// two agents' chrome at once
	both := cap4578{tail: slices.Concat(load4578(t, "codex-default-row-3528/codex-held-chip.json").tail, idle.tail)}
	if got := reading4578(both); got != ResetUnrecognized {
		t.Fatalf("two agents on one screen read %s, want unrecognized", got)
	}
	// a screen that only Orca's identity says is an agent, with no chrome of its own
	bare := cap4578{tail: []string{"some output", "more output", ""}}
	if got := reading4578(bare); got != ResetUnrecognized {
		t.Fatalf("an unrecognized screen read %s", got)
	}
}

// The other callers keep their reading: the same screens, through Classify and ReadComposer (which `team push`,
// delivery and every other typing caller stand on), read exactly as before this change.
func TestOtherCallersReadTheSameScreensAsBefore4578(t *testing.T) {
	type want struct {
		status ts.Status
		prompt ts.Prompt
	}
	for path, w := range map[string]want{
		"queued-hint-4553/queued-hint.json":            {ts.Locked, ts.PromptNotEmpty}, // narrow: ready
		"manual-mode-3863/manual-working.json":         {ts.Locked, ts.PromptEmpty},    // narrow: ready
		"update-installed-4566/waiting-for-agent.json": {ts.Busy, ts.PromptUnknown},
		"manual-mode-3863/plan-mode.json":              {ts.Locked, ts.PromptUnknown},
		"manual-mode-3863/manual-typed.json":           {ts.Locked, ts.PromptNotEmpty},
		"manual-mode-3863/manual-done.json":            {ts.Idle, ts.PromptEmpty},
	} {
		t.Run(path, func(t *testing.T) {
			c := load4578(t, path)
			o := Classify(agent("claude"), c.screen(), now)
			if o.Status != w.status || o.Prompt != w.prompt {
				t.Fatalf("Classify reads %v/%v, want %v/%v: the narrow reading must not change it", o.Status, o.Prompt, w.status, w.prompt)
			}
		})
	}
	c := load4578(t, "queued-hint-4553/queued-hint.json")
	if st, _ := ReadComposer(c.screen(), "claude"); st != ComposerDraft {
		t.Fatalf("ReadComposer reads the queued hint as %v: every other caller still holds it as a draft (cli#3976)", st)
	}
	if !ShowsQueuedHint(c.screen(), "claude") {
		t.Fatal("ShowsQueuedHint changed")
	}
}

// Orca's identity alone is not a screen that draws the agent: a box with no agent chrome, on a terminal Orca says is
// Claude, is not ready; only a dialog (which hides the chrome) may stand on the identity.
func TestIdentityAloneIsNotAScreenThatDrawsTheAgent4578(t *testing.T) {
	rule := strings.Repeat("─", 40)
	box := cap4578{tail: []string{"output of something", rule, "❯ ", rule}}
	if got := reading4578(box); got != ResetUnrecognized {
		t.Fatalf("a box with no chrome on an identified terminal read %s", got)
	}
}
