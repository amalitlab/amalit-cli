package orca

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// hadron-cli#4142 (PR B): the engine behind the clear-based self reset types only at an idle, EMPTY prompt of the
// terminal it was given, checked twice, and never into a dialog.

// scriptOrca answers `orca terminal list|read|send` from a script: each read takes the next screen (the last one
// repeats), each list asks listFn for the terminals, and every send is recorded.
type scriptOrca struct {
	mu      sync.Mutex
	screens [][]string
	drafts  []string // a read's `draft` (Orca's own reading of the box), parallel to screens; "" omits it
	reads   int
	lists   int
	listFn  func(n int) []map[string]any
	stages  []string // a send's prompt stages; nil means ["submitted"]
	refuse  bool
	cmds    []string
}

func (s *scriptOrca) run(_ context.Context, argv []string) orcaterm.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cmds = append(s.cmds, strings.Join(argv, " "))
	switch argv[0] + " " + argv[1] {
	case "terminal list":
		s.lists++
		b, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"terminals": s.listFn(s.lists)}})
		return orcaterm.Result{Stdout: string(b)}
	case "terminal read":
		i := s.reads
		if i >= len(s.screens) {
			i = len(s.screens) - 1
		}
		s.reads++
		tm := map[string]any{"source": "screen", "tail": s.screens[i]}
		if i < len(s.drafts) && s.drafts[i] != "" {
			tm["draft"] = s.drafts[i]
		}
		b, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"terminal": tm}})
		return orcaterm.Result{Stdout: string(b)}
	case "terminal send":
		if s.refuse {
			return orcaterm.Result{Code: 1, Stdout: `{"ok":false,"error":{"code":"terminal_busy"}}`}
		}
		stages := s.stages
		if stages == nil {
			stages = []string{"submitted"}
		}
		b, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"send": map[string]any{"accepted": true, "prompt": map[string]any{"stages": stages}}}})
		return orcaterm.Result{Stdout: string(b)}
	}
	return orcaterm.Result{Code: 1}
}

func (s *scriptOrca) sends() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, c := range s.cmds {
		if strings.HasPrefix(c, "terminal send") {
			out = append(out, c)
		}
	}
	return out
}

func (s *scriptOrca) client() *orcaterm.Client { return orcaterm.NewClient(orcaterm.Guard(s.run)) }

func oneTerm(worktree string) func(int) []map[string]any {
	return func(int) []map[string]any { return []map[string]any{term("term_c", worktree, "claude")} }
}

// stepClock is a clock that sleeping advances, so a wait of minutes runs instantly.
func stepClock(limit time.Duration) (TypeClock, *time.Time) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	c := TypeClock{
		Now:      func() time.Time { return now },
		Sleep:    func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil },
		Poll:     time.Second,
		Deadline: now.Add(limit),
	}
	return c, &now
}

func clearStep() TypeStep {
	return TypeStep{
		Handle: "term_c", Worktree: "/w/claude",
		Text: func(family string) (string, bool) { return ClearCommandFor(family) },
	}
}

func TestTypeWaitsForAnEmptyPromptAndTypesOnce4142(t *testing.T) {
	s := &scriptOrca{
		// busy, then idle but a draft in the box (tui-idle alone would type here), then idle and empty, and the
		// second check's read.
		screens: [][]string{busyScreen, draftScreen, idleScreen, idleScreen},
		listFn:  oneTerm("/w/claude"),
	}
	c, _ := stepClock(10 * time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), c)
	if got.Outcome != TypeSent || got.Family != "claude" {
		t.Fatalf("want sent for claude, got %+v", got)
	}
	sends := s.sends()
	if len(sends) != 1 || !strings.Contains(sends[0], "--text /clear --enter") {
		t.Fatalf("exactly one /clear, got %q", sends)
	}
	if s.reads < 4 {
		t.Errorf("the send came after %d reads; busy, draft and idle came first and the second check read again", s.reads)
	}
}

func TestTypeNeverTypesIntoADialog4142(t *testing.T) {
	s := &scriptOrca{screens: [][]string{menuScreen}, listFn: oneTerm("/w/claude")}
	c, _ := stepClock(10 * time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), c)
	if got.Outcome != TypeBlockedDialog {
		t.Fatalf("want blocked_dialog, got %+v", got)
	}
	if n := len(s.sends()); n != 0 {
		t.Fatalf("a dialog is never typed into; %d sends", n)
	}
}

func TestTypeTimesOutWhileBusyAndWhileADraftStaysAndTypesNothing4142(t *testing.T) {
	for name, c := range map[string]struct {
		screen [][]string
		want   TypeOutcome
	}{"busy": {[][]string{busyScreen}, TypeTimeout}, "draft": {[][]string{draftScreen}, TypeDraft}} {
		t.Run(name, func(t *testing.T) {
			s := &scriptOrca{screens: c.screen, listFn: oneTerm("/w/claude")}
			clock, now := stepClock(5 * time.Minute)
			got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), clock)
			if got.Outcome != c.want {
				t.Fatalf("want %s, got %+v", c.want, got)
			}
			if n := len(s.sends()); n != 0 {
				t.Fatalf("nothing is typed after the deadline; %d sends", n)
			}
			if now.Before(clock.Deadline) {
				t.Errorf("it gave up at %v, before its deadline %v", *now, clock.Deadline)
			}
		})
	}
}

func TestTypeRequiresATurnStartWhenAsked4142(t *testing.T) {
	for name, c := range map[string]struct {
		stages []string
		want   TypeOutcome
	}{
		"accepted, no turn": {[]string{"submitted"}, TypeNotStarted},
		"accepted, turn":    {[]string{"submitted", "turn_started"}, TypeSent},
	} {
		t.Run(name, func(t *testing.T) {
			s := &scriptOrca{screens: [][]string{idleScreen}, listFn: oneTerm("/w/claude"), stages: c.stages}
			step := clearStep()
			step.NeedTurn = true
			clock, _ := stepClock(time.Minute)
			if got := TypeAtEmptyPrompt(context.Background(), s.client(), step, clock); got.Outcome != c.want {
				t.Fatalf("want %s, got %+v", c.want, got)
			}
		})
	}
	// A send Orca refuses is not_started with its code, whatever NeedTurn says.
	s := &scriptOrca{screens: [][]string{idleScreen}, listFn: oneTerm("/w/claude"), refuse: true}
	clock, _ := stepClock(time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), clock)
	if got.Outcome != TypeNotStarted || got.OrcaCode != "terminal_busy" {
		t.Fatalf("a refused send is not_started with Orca's code, got %+v", got)
	}
}

func TestTypeRefusesAChangedIncarnationBetweenTheCheckAndTheSend4142(t *testing.T) {
	s := &scriptOrca{screens: [][]string{idleScreen}, listFn: func(n int) []map[string]any {
		m := term("term_c", "/w/claude", "claude")
		if n > 1 {
			m["incarnationId"] = "inc-other" // the second list: another process behind the same handle
		}
		return []map[string]any{m}
	}}
	clock, _ := stepClock(time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), clock)
	if got.Outcome != TypeMismatch {
		t.Fatalf("want terminal_mismatch, got %+v", got)
	}
	if n := len(s.sends()); n != 0 {
		t.Fatalf("a changed process is never typed into; %d sends", n)
	}
}

func TestTypeRefusesAHandleOutsideTheWorktree4142(t *testing.T) {
	s := &scriptOrca{screens: [][]string{idleScreen}, listFn: oneTerm("/w/someone-else")}
	clock, _ := stepClock(time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), clock)
	if got.Outcome != TypeMismatch {
		t.Fatalf("want terminal_mismatch, got %+v", got)
	}
	if n := len(s.sends()); n != 0 {
		t.Fatalf("a terminal outside the binding's worktree is never typed into; %d sends", n)
	}
}

func TestTypeRefusesAGoneTerminalAndAKnownIncarnationThatChanged4142(t *testing.T) {
	gone := &scriptOrca{screens: [][]string{idleScreen}, listFn: func(int) []map[string]any { return nil }}
	clock, _ := stepClock(time.Minute)
	if got := TypeAtEmptyPrompt(context.Background(), gone.client(), clearStep(), clock); got.Outcome != TypeMismatch {
		t.Fatalf("a terminal that is not listed: %+v", got)
	}
	// A second step is given the incarnation the first one saw; a different process refuses.
	s := &scriptOrca{screens: [][]string{idleScreen}, listFn: oneTerm("/w/claude")}
	step := clearStep()
	step.Incarnation = "inc-from-the-first-step"
	clock, _ = stepClock(time.Minute)
	if got := TypeAtEmptyPrompt(context.Background(), s.client(), step, clock); got.Outcome != TypeMismatch || len(s.sends()) != 0 {
		t.Fatalf("a different process than the first step saw: %+v, sends %q", got, s.sends())
	}
}

// Two agent terminals in one worktree: the handle in an environment cannot be told apart from the other chat by
// anything the helper can prove, so it types into neither.
func TestTypeRefusesWhenAnotherAgentTerminalSharesTheWorktree4142(t *testing.T) {
	s := &scriptOrca{screens: [][]string{idleScreen}, listFn: func(int) []map[string]any {
		return []map[string]any{term("term_c", "/w/claude", "claude"), term("term_other", "/w/claude", "claude")}
	}}
	clock, _ := stepClock(time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), clock)
	if got.Outcome != TypeMismatch {
		t.Fatalf("want terminal_mismatch, got %+v", got)
	}
	if n := len(s.sends()); n != 0 {
		t.Fatalf("nothing is typed when the chat cannot be told from another; %d sends", n)
	}
	// A bare shell beside the agent (no agent identity) is not another chat.
	s = &scriptOrca{screens: [][]string{idleScreen}, listFn: func(int) []map[string]any {
		return []map[string]any{term("term_c", "/w/claude", "claude"), term("term_sh", "/w/claude", "")}
	}}
	clock, _ = stepClock(time.Minute)
	if got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), clock); got.Outcome != TypeSent {
		t.Fatalf("a shell next to the agent does not block the clear: %+v", got)
	}
}

// The second look is the guard against text typed into the box between the two reads: ready once is not enough.
func TestTypeReadsTheBoxAgainBeforeTypingAndWaitsIfItFilled4142(t *testing.T) {
	// idle and empty, then (second look) a draft appeared, then busy, then idle and empty twice.
	s := &scriptOrca{screens: [][]string{idleScreen, draftScreen, busyScreen, idleScreen, idleScreen}, listFn: oneTerm("/w/claude")}
	c, _ := stepClock(10 * time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), c)
	if got.Outcome != TypeSent {
		t.Fatalf("it types once the box is empty on two reads in a row: %+v", got)
	}
	if s.reads < 5 {
		t.Fatalf("nothing is typed while the second look shows a draft; sent after only %d reads", s.reads)
	}
	if n := len(s.sends()); n != 1 {
		t.Fatalf("one send, got %d", n)
	}
	// A second look that is only busy waits too, and with no empty read before the deadline nothing is typed.
	s = &scriptOrca{screens: [][]string{idleScreen, busyScreen, busyScreen, busyScreen}, listFn: oneTerm("/w/claude")}
	c, _ = stepClock(time.Minute)
	if got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), c); got.Outcome == TypeSent || len(s.sends()) != 0 {
		t.Fatalf("a busy second look types nothing: %+v sends=%q", got, s.sends())
	}
}

func TestTypeTypesNothingWhenTheSecondLookShowsAnotherFamily4142(t *testing.T) {
	// The first look is an idle Claude Code; the second, an idle Codex: not the agent the first look decided on.
	s := &scriptOrca{screens: [][]string{idleScreen, codexScreen, idleScreen, codexScreen, idleScreen, codexScreen}, listFn: func(call int) []map[string]any {
		if call%2 == 1 { // every first look is Claude Code, every second look Codex: the two never agree
			return []map[string]any{term("term_c", "/w/claude", "claude")}
		}
		return []map[string]any{term("term_c", "/w/claude", "codex")}
	}}
	c, _ := stepClock(time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), c)
	if got.Outcome == TypeSent || len(s.sends()) != 0 {
		t.Fatalf("a different agent on the second look types nothing: %+v sends=%q", got, s.sends())
	}
}
