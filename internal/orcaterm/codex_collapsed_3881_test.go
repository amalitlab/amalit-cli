package orcaterm

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// cli#3881: a Codex 0.174.0 turn that ran a command draws `▸ Worked for …`
// ABOVE its answer, so the newest row above the composer is the answer and no
// idle marker was read. The fixtures are live screens
// (testdata/codex-collapsed-3881/README.md).
func collapsedScreen(t *testing.T, name string) *Screen {
	t.Helper()
	b, err := os.ReadFile("testdata/codex-collapsed-3881/" + name + ".json")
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

func TestCodexCollapsedTurnReadsIdle3881(t *testing.T) {
	for _, name := range []string{"command-one-word", "command-one-word-tip", "command-paragraphs-tip", "no-command"} {
		t.Run(name, func(t *testing.T) {
			sc := collapsedScreen(t, name)
			if live, reason := IdleProof(sc.Tail, "codex"); live != Idle || reason != "completed-turn" {
				t.Errorf("IdleProof = %q %q, want idle completed-turn", live, reason)
			}
			obs := Classify(Terminal{Connected: true, Writable: true}, sc, time.Now())
			if obs.Status != "idle" || obs.Prompt != "empty" {
				t.Errorf("Classify = %s/%s/%s, want idle/empty", obs.Status, obs.Prompt, obs.Reason)
			}
		})
	}
}

// While the answer streams Codex draws no `Working` row. The turn has no header
// yet, and the footer offers the interrupt.
func TestStreamingCodexAnswerIsNotIdle3881(t *testing.T) {
	for _, name := range []string{"streaming-paragraphs", "streaming-list"} {
		t.Run(name, func(t *testing.T) {
			if live, reason := IdleProof(collapsedScreen(t, name).Tail, "codex"); live == Idle {
				t.Errorf("IdleProof = idle %q, want it held", reason)
			}
		})
	}
}

// A known limit: with the header scrolled off, nothing on screen says the
// answer is complete.
func TestCodexAnswerWithoutItsHeaderHolds3881(t *testing.T) {
	if live, reason := IdleProof(collapsedScreen(t, "long-answer-header-off-screen").Tail, "codex"); live != Unknown {
		t.Errorf("IdleProof = %q %q, want unknown", live, reason)
	}
}

// An answer taller than the idle proof's 16-row window is still read back to
// its header.
func TestLongCodexAnswerUnderItsHeaderReadsIdle3881(t *testing.T) {
	base := collapsedScreen(t, "command-one-word").Tail
	at := lastPromptLine(base)
	tail := slices.Insert(slices.Clone(base), at, slices.Repeat([]string{"  more of the answer"}, 30)...)
	if live, reason := IdleProof(tail, "codex"); live != Idle {
		t.Errorf("IdleProof = %q %q, want idle", live, reason)
	}
}

// The forms of the header's label Codex 0.174.0 writes for a same-day turn.
func TestCodexWorkHeaderLabels3881(t *testing.T) {
	base := collapsedScreen(t, "command-one-word").Tail
	at := lastPromptLine(base)
	for _, label := range []string{"<1s • 7:44 PM", "59s • 16:32", "1m 14s • 3:16 AM", "2h 0m 3s • 12:00 PM"} {
		tail := slices.Replace(slices.Clone(base), at-2, at-1, "▸ Worked for "+label)
		if live, reason := IdleProof(tail, "codex"); live != Idle {
			t.Errorf("%q: IdleProof = %q %q, want idle", label, live, reason)
		}
	}
}

// Each variant changes one thing about the completed screen. base ends:
// header, "• listed", the Tip row, the composer.
func TestNearCodexCollapsedTurnHolds3881(t *testing.T) {
	base := collapsedScreen(t, "command-one-word-tip").Tail
	at := lastPromptLine(base)
	header, answer, tip := at-3, at-2, at-1
	if !strings.HasPrefix(base[header], "▸ Worked for ") || base[answer] != "• listed" || !strings.HasPrefix(base[tip], "  └ Tip: ") {
		t.Fatalf("the fixture's rows moved: %q", base[header:at])
	}
	insert := func(i int, rows ...string) []string { return slices.Insert(slices.Clone(base), i, rows...) }
	replace := func(i int, row string) []string { return slices.Replace(slices.Clone(base), i, i+1, row) }
	cases := map[string][]string{
		"no header":                       slices.Delete(slices.Clone(base), header, header+1),
		"an indented header":              replace(header, "  "+base[header]),
		"a header with no clock":          replace(header, "▸ Worked for 4s"),
		"a header with a trailing word":   replace(header, base[header]+" so far"),
		"a fold with no completion":       replace(header, "▸ 3 previous messages"),
		"an expanded header":              replace(header, "▾ Worked for 4s • 7:45 PM"),
		"prose between header and answer": insert(answer, "something else"),
		"a second block after the answer": insert(tip, "• Now one more thing"),
		"a later prompt's echo":           insert(tip, "› run it again"),
		"a later prompt and its stream":   insert(tip, "› run it again", "• Running it"),
		"a warning under the answer":      insert(tip, "⚠ Something went wrong"),
		"an unindented row in the answer": insert(tip, "trailing output"),
		"a running tool's rows":           insert(tip, "    ▸ Read listed"),
		"a tool's output row":             insert(tip, "  └ alpha"),
		"a Tip row that is not last":      insert(tip+1, "  and more"),
		"the footer says interruptible":   replace(len(base)-1, "  ← for agents · esc to interrupt"),
	}
	for name, tail := range cases {
		t.Run(name, func(t *testing.T) {
			if live, reason := IdleProof(tail, "codex"); live == Idle {
				t.Errorf("IdleProof = idle %q, want it held", reason)
			}
		})
	}
}

func TestRunningTurnUnderACodexWorkHeaderReadsBusy3881(t *testing.T) {
	base := collapsedScreen(t, "command-one-word").Tail
	at := lastPromptLine(base)
	tail := slices.Insert(slices.Clone(base), at, "• Working (3s • esc to interrupt)")
	if live, _ := IdleProof(tail, "codex"); live != Busy {
		t.Errorf("IdleProof = %q, want busy", live)
	}
}

// The shape is Codex's alone.
func TestCodexWorkHeaderDoesNotProveAClaudeScreen3881(t *testing.T) {
	base := collapsedScreen(t, "command-one-word").Tail
	at := lastPromptLine(base)
	tail := slices.Concat(base[:at], []string{"──────────", "❯", "──────────", "  ⏵⏵ bypass permissions on (shift+tab to cycle)"})
	if live, _ := IdleProof(tail, "claude"); live == Idle {
		t.Error("IdleProof = idle for claude, want it unproven")
	}
}

// The low-allowance warning (cli#3767) keeps its one place, directly above the
// composer; anywhere else it is output.
func TestCodexCollapsedTurnUnderTheAllowanceNotice3881(t *testing.T) {
	const notice = "⚠ Heads up, you have less than 5% of your weekly limit left. Run /status for a breakdown."
	base := collapsedScreen(t, "command-one-word-tip").Tail
	at := lastPromptLine(base)
	if live, reason := IdleProof(slices.Insert(slices.Clone(base), at, notice), "codex"); live != Idle {
		t.Errorf("above the composer: IdleProof = %q %q, want idle", live, reason)
	}
	for name, tail := range map[string][]string{
		"blank-separated from the composer": slices.Insert(slices.Clone(base), at, notice, ""),
		"above the answer":                  slices.Insert(slices.Clone(base), at-2, notice),
	} {
		if live, reason := IdleProof(tail, "codex"); live == Idle {
			t.Errorf("%s: IdleProof = idle %q, want it held", name, reason)
		}
	}
}

// The frame right after a submission: Codex draws the prompt's echo as the
// composer clears, before any `Working` row, so an earlier turn's header no
// longer reaches the composer.
func TestJustSubmittedCodexPromptIsNotIdle3881(t *testing.T) {
	for _, name := range []string{"submitted-no-working-row", "submitted-first-prompt"} {
		t.Run(name, func(t *testing.T) {
			if live, reason := IdleProof(collapsedScreen(t, name).Tail, "codex"); live == Idle {
				t.Errorf("IdleProof = idle %q, want it held", reason)
			}
		})
	}
}

// A capture cut off at the composer shows no footer to say the turn is over.
func TestCodexCollapsedTurnWithNoFooterHolds3881(t *testing.T) {
	base := collapsedScreen(t, "command-one-word").Tail
	at := lastPromptLine(base)
	for name, tail := range map[string][]string{
		"nothing below the composer": base[:at+1],
		"only blank rows below":      slices.Concat(base[:at+1], []string{"", "  "}),
	} {
		if live, reason := IdleProof(tail, "codex"); live == Idle {
			t.Errorf("%s: IdleProof = idle %q, want it held", name, reason)
		}
	}
}

// Only the idle footer says the turn is over: `? for shortcuts` in its place,
// and nothing else under the composer that is not footer.
func TestCodexCollapsedTurnNeedsTheIdleFooter3881(t *testing.T) {
	base := collapsedScreen(t, "command-one-word").Tail
	at := lastPromptLine(base)
	status := base[at+1]
	for name, below := range map[string][]string{
		"the status row alone":          {status},
		"a footer cut short":            {status, "  ← for agents"},
		"a half-drawn hint":             {status, "  ← for agents · ? for short"},
		"an unrelated row":              {"trailing output"},
		"an unrelated row and the hint": {"trailing output", "  ? for shortcuts"},
	} {
		if live, reason := IdleProof(slices.Concat(base[:at+1], below), "codex"); live == Idle {
			t.Errorf("%s: IdleProof = idle %q, want it held", name, reason)
		}
	}
	for name, below := range map[string][]string{
		"the bare hint":   {status, "  ? for shortcuts"},
		"context left":    {status, "  62% context left · ? for shortcuts"},
		"the default row": {status, "  [default]", "  ← for agents · ? for shortcuts      ⚠ 1 warning · f2 to view"},
	} {
		if live, reason := IdleProof(slices.Concat(base[:at+1], below), "codex"); live != Idle {
			t.Errorf("%s: IdleProof = %q %q, want idle", name, live, reason)
		}
	}
}

// A footer offering the interrupt says a turn is running, whatever else it
// offers, on the same row or another.
func TestCodexInterruptFooterVetoesTheIdleHint3881(t *testing.T) {
	base := collapsedScreen(t, "command-one-word").Tail
	at := lastPromptLine(base)
	status := base[at+1]
	for name, below := range map[string][]string{
		"both hints on one row":   {status, "  ← for agents · esc to interrupt · ? for shortcuts"},
		"the interrupt row first": {status, "  ← for agents · esc to interrupt", "  ? for shortcuts"},
		"the shortcuts row first": {status, "  ? for shortcuts", "  ← for agents · esc to interrupt"},
	} {
		if live, reason := IdleProof(slices.Concat(base[:at+1], below), "codex"); live == Idle {
			t.Errorf("%s: IdleProof = idle %q, want it held", name, reason)
		}
	}
}
