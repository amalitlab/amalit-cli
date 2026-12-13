package orcaterm

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	ts "github.com/hadron-memory/hadron-cli/internal/terminalstatus"
)

// cli#3759: Claude Code's optional session survey sits above an empty composer.
// It is not a question the agent is waiting on, so an idle worker under it must
// read idle, not locked (unrecognized). The capture is real (testdata/session-survey-3759/README.md).

const (
	survey3759Question = "● How is Claude doing this session? (optional)"
	survey3759Options  = "  1: Bad    2: Fine   3: Good   0: Dismiss"
)

func surveyCapture3759(t *testing.T) *Screen {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "session-survey-3759", "survey-above-empty-composer.json"))
	if err != nil {
		t.Fatal(err)
	}
	sc := NewClient(func(context.Context, []string) Result { return Result{Stdout: string(b)} }).ReadScreen(context.Background(), "h")
	if sc == nil {
		t.Fatal("unreadable capture")
	}
	return sc
}

// The post-turn form, quoted from the issue (Xanthos 2026-12-12 19:02Z).
var surveyAfterTurn3759 = []string{
	"✻ Cooked for 2m 21s · done 7:02 PM",
	survey3759Question,
	survey3759Options,
	rule, "❯ ", rule,
	"  ⏵⏵ bypass permissions on (shift+tab to cycle)",
}

func TestSurveyAboveAnEmptyComposerReadsIdle3759(t *testing.T) {
	for name, sc := range map[string]*Screen{
		"after a turn":      fix(surveyAfterTurn3759),
		"empty-box variant": fix([]string{"✻ Cooked for 2m 21s · done 7:02 PM", survey3759Question, survey3759Options, "", rule, "❯", rule, "", claudeHint}),
	} {
		t.Run(name, func(t *testing.T) {
			if live, reason := IdleProof(sc.Tail, "claude"); live != Idle {
				t.Fatalf("IdleProof = %s/%s, want idle", live, reason)
			}
			got := Classify(agent("claude"), sc, now)
			if got.Status != ts.Idle || got.Prompt != ts.PromptEmpty {
				t.Fatalf("got %s/%s/%q, want idle/empty", got.Status, got.Prompt, got.Reason)
			}
		})
	}
}

// The real capture is a fresh launch (the survey can be forced only there), and
// its 40-row screen pads the logo out of the proof window, so it has no idle
// evidence either way. What it pins is that the survey is skipped, not judged:
// the verdict is the one the same screen gets without the two survey lines.
func TestSurveyInTheRealCaptureIsSkippedChrome3759(t *testing.T) {
	sc := surveyCapture3759(t)
	var without []string
	for _, l := range sc.Tail {
		if squash(l) != squash(survey3759Question) && squash(l) != squash(survey3759Options) {
			without = append(without, l)
		}
	}
	if len(without) != len(sc.Tail)-2 {
		t.Fatalf("capture lost %d lines, want the 2 survey lines", len(sc.Tail)-len(without))
	}
	liveWith, reasonWith := IdleProof(sc.Tail, "claude")
	liveWithout, reasonWithout := IdleProof(without, "claude")
	if liveWith != liveWithout || reasonWith != reasonWithout || reasonWith == "unrecognized-chrome" {
		t.Fatalf("with the survey %s/%s, without it %s/%s", liveWith, reasonWith, liveWithout, reasonWithout)
	}
	if got := Classify(agent("claude"), sc, now); got.Prompt != ts.PromptEmpty {
		t.Fatalf("prompt = %s, want empty", got.Prompt)
	}
}

// The survey is chrome, never evidence: with nothing else above it the proof is
// still missing, and a running turn is still busy.
func TestSurveyAloneIsNotIdleProof3759(t *testing.T) {
	tail := []string{survey3759Question, survey3759Options, rule, "❯ ", rule, claudeHint}
	if live, _ := IdleProof(tail, "claude"); live == Idle {
		t.Fatal("a survey with no completed turn read idle")
	}
	busy := []string{"✽ Bunning… (5m 55s · ↓ 15.6k tokens)", survey3759Question, survey3759Options, rule, "❯ ", rule, claudeHint}
	if got := Classify(agent("claude"), fix(busy), now); got.Status != ts.Busy {
		t.Fatalf("a running turn under the survey read %s", got.Status)
	}
}

// A numbered menu or a draft under the survey stays held; so does a survey line
// that is not the exact shape.
func TestSurveyDoesNotLiftMenusDraftsOrOtherShapes3759(t *testing.T) {
	done := []string{"✻ Cooked for 2m 21s · done 7:02 PM", survey3759Question, survey3759Options}
	menu := append(append([]string{}, done...), "Do you want to proceed?", "❯ 1. Yes", "  2. No, and tell Claude what to do differently (esc)")
	got := Classify(agent("claude"), fix(menu), now)
	if got.Status != ts.Locked || got.Prompt != ts.PromptMenu {
		t.Fatalf("menu under the survey: %s/%s/%q, want locked/menu", got.Status, got.Prompt, got.Reason)
	}
	draft := &Screen{Source: "screen", Tail: surveyAfterTurn3759, Draft: "half a thought"}
	if got := Classify(agent("claude"), draft, now); got.Status == ts.Idle || got.Prompt != ts.PromptNotEmpty {
		t.Fatalf("draft under the survey: %s/%s, want a draft that is not idle", got.Status, got.Prompt)
	}
	for _, other := range []string{
		"● How is Claude doing this session? Pick one",
		"● Do you want to proceed? (optional)",
		"  1: Yes    2: No",
	} {
		tail := []string{"✻ Cooked for 2m 21s · done 7:02 PM", other, rule, "❯ ", rule, claudeHint}
		if live, _ := IdleProof(tail, "claude"); live == Idle {
			t.Errorf("%q was skipped as survey chrome", other)
		}
	}
}

// Review fix (#3763): the survey is recognised only as the ordered question+answer
// pair, and only for Claude. Each row alone, or the pair reversed, is not chrome,
// and a Codex screen's reading never changes.
func TestSurveyRowsAloneOrReversedAreNotSkipped3759(t *testing.T) {
	for name, rows := range map[string][]string{
		"question alone": {survey3759Question},
		"options alone":  {survey3759Options},
		"reversed":       {survey3759Options, survey3759Question},
	} {
		t.Run(name, func(t *testing.T) {
			tail := append([]string{"✻ Cooked for 2m 21s · done 7:02 PM"}, rows...)
			tail = append(tail, rule, "❯ ", rule, claudeHint)
			if live, _ := IdleProof(tail, "claude"); live == Idle {
				t.Fatal("a lone or reversed survey row was skipped as chrome")
			}
		})
	}
}

func TestSurveyDoesNotChangeCodexReads3759(t *testing.T) {
	for _, rows := range [][]string{
		{survey3759Question, survey3759Options},
		{survey3759Question},
		{survey3759Options},
	} {
		tail := append(append([]string{"Worked for 1s"}, rows...), "› Ask Codex to do anything")
		if live, _ := IdleProof(tail, "codex"); live == Idle {
			t.Fatalf("survey rows %q lifted a Codex screen to idle", rows)
		}
	}
}
