package orcaterm

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	ts "github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// cli#4576: after its own /clear, `reset-context`'s helper must read the fresh screen as idle, whatever startup notices
// Claude Code draws under the logo. The captures are real 2.1.358 screens (testdata/clear-notices-4576/README.md).

func clearCapture4576(t *testing.T, name string) *Screen {
	t.Helper()
	b, err := os.ReadFile("testdata/clear-notices-4576/" + name)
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

var clearTerm4576 = Terminal{Connected: true, Writable: true}

var clearNow4576 = time.Date(2026, 12, 28, 0, 30, 0, 0, time.UTC)

const (
	mailRow4576   = "✉ You've got mail · a letter from the Claude Code team · /letter to open"
	modelRow4576  = "Dream even bigger with Opus 5.6 and Sonnet 5.6. /model to switch"
	hiddenRow4576 = "1 more notice hidden (ctrl+o to expand)"
)

// The cause, pinned (it passes today): the newest row above the box is a startup notice row, which the ordinary reading
// cannot place, so the empty box is never proven idle. Bo's reset waited on this. Both captures stop at the same row.
func TestTheStartupNoticeRowsAreWhatTheOrdinaryReadingCannotPlace4576(t *testing.T) {
	for _, name := range []string{"mail-notice.json", "model-notice.json"} {
		t.Run(name, func(t *testing.T) {
			sc := clearCapture4576(t, name)
			if got := UnmatchedLine(sc.Tail, "claude"); got != hiddenRow4576 {
				t.Fatalf("the unmatched row is the hidden-notices row under the notice, got %q", got)
			}
			obs := Classify(clearTerm4576, sc, clearNow4576)
			if obs.Status == ts.Idle || obs.Prompt != ts.PromptEmpty {
				t.Fatalf("today's reading: an empty box that is not proven idle, got status %v prompt %v", obs.Status, obs.Prompt)
			}
		})
	}
	// Without the hidden-notices row the mail row itself is the one that stops it.
	sc := clearCapture4576(t, "mail-notice.json")
	tail := slices.DeleteFunc(slices.Clone(sc.Tail), func(l string) bool { return strings.Contains(l, "more notice") })
	if got := UnmatchedLine(tail, "claude"); got != mailRow4576 {
		t.Errorf("the mail notice alone stops it too, got %q", got)
	}
}

// The fix: both captured screens read idle at an empty prompt after a clear, whichever notice is in the slot.
func TestAClearedScreenReadsIdleAtAnEmptyPromptWithAnyStartupNotice4576(t *testing.T) {
	for _, name := range []string{"mail-notice.json", "model-notice.json"} {
		t.Run(name, func(t *testing.T) {
			obs := ClassifyAfterClear(clearTerm4576, clearCapture4576(t, name), clearNow4576)
			if obs.Status != ts.Idle || obs.Prompt != ts.PromptEmpty {
				t.Fatalf("want idle at an empty prompt, got status %v prompt %v reason %v", obs.Status, obs.Prompt, obs.Reason)
			}
		})
	}
}

// Everything else that holds a typing back still does, in the cleared screen's own shape.
func TestAClearedScreenThatIsNotJustTheBannerStillBlocksTyping4576(t *testing.T) {
	base := clearCapture4576(t, "mail-notice.json").Tail
	rule := slices.IndexFunc(base, func(l string) bool { return strings.HasPrefix(l, "──") })
	above := func(rows ...string) []string { return slices.Concat(base[:rule], rows, base[rule:]) }
	for name, c := range map[string]struct {
		tail  []string
		draft string
	}{
		"a turn is running":                     {tail: above("❯ [amalit reset] boot", "✻ Pondering… (3s · esc to interrupt)")},
		"a spinner row among the notices":       {tail: above("✽ Bunning… (5m 55s · ↓ 1.2k tokens)")},
		"a prompt echo and its answer":          {tail: above("❯ say hi", "● hi")},
		"a draft in the box":                    {tail: slices.Concat(base[:rule+1], []string{"❯ half a thou"}, base[rule+2:]), draft: "half a thou"},
		"a menu under the notices":              {tail: above("Choose the text style that looks best with your terminal", " ❯ ✔ Auto (match terminal)", "   Dark mode")},
		"a row under the box that is no footer": {tail: slices.Concat(base, []string{"  ⚠ something new under the box"})},
	} {
		t.Run(name, func(t *testing.T) {
			obs := ClassifyAfterClear(clearTerm4576, &Screen{Source: SourceScreen, Tail: c.tail, Draft: c.draft}, clearNow4576)
			if obs.Status == ts.Idle && obs.Prompt == ts.PromptEmpty {
				t.Errorf("must not read idle at an empty prompt: %v", c.tail)
			}
		})
	}
}

// A notice row that comes after a prompt echo is conversation, not a startup notice: the allowance is for the rows right
// under the logo block, before any turn, and nothing else.
func TestARowAfterAPromptEchoIsNotAStartupNotice4576(t *testing.T) {
	base := clearCapture4576(t, "mail-notice.json").Tail
	rule := slices.IndexFunc(base, func(l string) bool { return strings.HasPrefix(l, "──") })
	tail := slices.Concat(base[:rule], []string{"❯ say hi", "● hi", "  " + mailRow4576}, base[rule:])
	if obs := ClassifyAfterClear(clearTerm4576, &Screen{Source: SourceScreen, Tail: tail}, clearNow4576); obs.Status == ts.Idle {
		t.Errorf("a notice-shaped row below a turn must not be skipped: %v", obs.Status)
	}
}

// team push, delivery and every other reader keep today's reading (cli#3890): the mail screen is still not proven idle
// by the ordinary proof. Only reset-context's own post-clear check uses ClassifyAfterClear.
func TestOnlyTheAfterClearReadingAcceptsTheStartupNotices4576(t *testing.T) {
	for _, name := range []string{"mail-notice.json", "model-notice.json"} {
		sc := clearCapture4576(t, name)
		if live, _ := IdleProofAt(sc, "claude", clearNow4576); live == Idle {
			t.Errorf("%s: the ordinary idle proof must stay unproven", name)
		}
		if obs := Classify(clearTerm4576, sc, clearNow4576); obs.Status == ts.Idle {
			t.Errorf("%s: Classify must stay unproven", name)
		}
	}
}

// Only reset-context's post-clear step may read a screen as a cleared one: every other caller (team push, delivery, host
// move, probes, `orca terminal context reset`) stays on Classify / IdleProofAt, pinned above (cli#3890).
func TestOnlyTheTypingEngineCallsTheAfterClearReading4576(t *testing.T) {
	var callers []string
	err := filepath.WalkDir("../../internal", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, rerr := os.ReadFile(path)
		if rerr == nil && strings.Contains(string(b), "ClassifyAfterClear") {
			callers = append(callers, filepath.ToSlash(strings.TrimPrefix(path, "../../")))
		}
		return rerr
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(callers)
	if want := []string{"internal/cmd/orca/type_at_prompt.go", "internal/orcaterm/classify.go"}; !slices.Equal(callers, want) {
		t.Fatalf("callers %v, want %v", callers, want)
	}
}

// The fleet's footer: the same cleared screens under `bypass permissions on`, read the same way (cli#4576, Peter #213665).
func TestTheBypassModeClearedScreenReadsTheSameWay4576(t *testing.T) {
	for _, name := range []string{"mail-notice-bypass.json", "model-notice-bypass.json"} {
		t.Run(name, func(t *testing.T) {
			sc := clearCapture4576(t, name)
			if !strings.Contains(strings.Join(sc.Tail, "\n"), "bypass permissions on") {
				t.Fatal("the fixture must carry the bypass footer")
			}
			obs := ClassifyAfterClear(clearTerm4576, sc, clearNow4576)
			if obs.Status != ts.Idle || obs.Prompt != ts.PromptEmpty {
				t.Fatalf("after the clear: want idle at an empty prompt, got status %v prompt %v reason %v", obs.Status, obs.Prompt, obs.Reason)
			}
			if live, _ := IdleProofAt(sc, "claude", clearNow4576); live == Idle {
				t.Error("the ordinary idle proof must stay unproven")
			}
			if o := Classify(clearTerm4576, sc, clearNow4576); o.Status == ts.Idle {
				t.Error("Classify must stay unproven")
			}
		})
	}
}

// Only a screen that opens with the logo is a fresh one: a listed notice drawn first, with any two rows after it, is not.
func TestAScreenThatDoesNotOpenWithTheLogoIsNotAFreshClear4576(t *testing.T) {
	base := clearCapture4576(t, "mail-notice.json").Tail
	rule := slices.IndexFunc(base, func(l string) bool { return strings.HasPrefix(l, "──") })
	box := base[rule:]
	for name, head := range map[string][]string{
		"a notice first, two arbitrary rows": {"  " + mailRow4576, "some output", "more output", "  " + hiddenRow4576},
		"a logo that is not the first row":   {"output above", base[0], base[1], base[2], "  " + mailRow4576},
		"the logo and an unknown row":        {base[0], base[1], base[2], "  something new above the box"},
	} {
		t.Run(name, func(t *testing.T) {
			sc := &Screen{Source: SourceScreen, Tail: slices.Concat(head, box)}
			if obs := ClassifyAfterClear(clearTerm4576, sc, clearNow4576); obs.Status == ts.Idle {
				t.Errorf("must stay unproven: %v", sc.Tail)
			}
		})
	}
}

// freshClearNotices itself: a logo with no notice row is not a screen with notices to excuse.
func TestFreshClearNoticesNeedsAtLeastOneListedNotice4576(t *testing.T) {
	base := clearCapture4576(t, "mail-notice.json").Tail
	rule := slices.IndexFunc(base, func(l string) bool { return strings.HasPrefix(l, "──") })
	if !freshClearNotices(base) {
		t.Fatal("the captured screen is a fresh clear")
	}
	if freshClearNotices(slices.Concat(base[:3], base[rule:])) {
		t.Error("a logo and no notice excuses nothing")
	}
}

// Only the one reason is excused: the same fresh-clear screen under any other Unknown reading stays unproven.
func TestOnlyAnUnrecognizedChromeReadingIsExcusedAfterAClear4576(t *testing.T) {
	tail := clearCapture4576(t, "mail-notice.json").Tail
	if !excuseAfterClear(true, "claude", Unknown, "unrecognized-chrome", hiddenRow4576, tail) {
		t.Fatal("the reading this exists for")
	}
	for name, c := range map[string]struct {
		after  bool
		family string
		live   Liveness
		why    string
		un     string
	}{
		"another reason":   {true, "claude", Unknown, "scrolled-up", hiddenRow4576},
		"no unmatched row": {true, "claude", Unknown, "unrecognized-chrome", ""},
		"not after clear":  {false, "claude", Unknown, "unrecognized-chrome", hiddenRow4576},
		"codex":            {true, "codex", Unknown, "unrecognized-chrome", hiddenRow4576},
		"busy":             {true, "claude", Busy, "unrecognized-chrome", hiddenRow4576},
	} {
		if excuseAfterClear(c.after, c.family, c.live, c.why, c.un, tail) {
			t.Errorf("%s must not be excused", name)
		}
	}
}
