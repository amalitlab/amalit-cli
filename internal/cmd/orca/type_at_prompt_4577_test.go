package orca

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

// amalit-cli#4577: a step that gives up on a screen it could not read idle names the line that held it (for the local
// record only), and every send reports the exit status the `orca` process gave, none when it never exited.

// unknownRowScreen4577 is an idle, empty Claude box with a row under it that no rule places: the acceptance case of
// #4577 ("an unknown row below the prompt box"). Both the input read and the typing step read it as unrecognized.
func unknownRowScreen4577() []string {
	return []string{"⏺ Done.", "✻ Worked for 3s · done 3:54 PM", rule, "❯ ", rule, "XYZZY strange row"}
}

func TestATimedOutStepNamesTheLineThatHeldItBack4577(t *testing.T) {
	screen := unknownRowScreen4577()
	s := &scriptOrca{screens: [][]string{screen}, listFn: oneTerm("/w/claude")}
	clock, _ := stepClock(time.Minute)
	got := TypeAtEmptyPrompt(context.Background(), s.client(), clearStep(), clock)
	if got.Outcome != TypeTimeout {
		t.Fatalf("the ordinary step never types on this screen: %+v", got)
	}
	want := orcaterm.UnmatchedLine(screen, "claude")
	if want != "XYZZY strange row" || got.Unmatched != want {
		t.Fatalf("Unmatched = %q, want the classifier's line %q", got.Unmatched, want)
	}
	// A busy screen holds nothing unknown: no line is named.
	s2 := &scriptOrca{screens: [][]string{busyScreen}, listFn: oneTerm("/w/claude")}
	clock2, _ := stepClock(time.Minute)
	if got := TypeAtEmptyPrompt(context.Background(), s2.client(), clearStep(), clock2); got.Unmatched != "" {
		t.Fatalf("a busy screen names no line: %q", got.Unmatched)
	}
}

// The helper's real clear step is Narrow (cli#4578): a screen its reader cannot place keeps the same line for the record,
// whether the step waits (timeout) or refuses at once (the recovery line).
func TestANarrowStepNamesTheLineThatHeldItBackToo4577(t *testing.T) {
	screen := unknownRowScreen4577()
	want := orcaterm.UnmatchedLine(screen, "claude")
	s := &scriptOrca{screens: [][]string{screen}, listFn: oneTerm("/w/claude")}
	clock, _ := stepClock(time.Minute)
	step := clearStep()
	step.Narrow = true
	if got := TypeAtEmptyPrompt(context.Background(), s.client(), step, clock); got.Outcome != TypeTimeout || got.Unmatched != want || want == "" {
		t.Fatalf("a waiting Narrow step: %+v, want line %q", got, want)
	}
	s2 := &scriptOrca{screens: [][]string{screen}, listFn: oneTerm("/w/claude")}
	clock2, _ := stepClock(time.Minute)
	step.NoWait = true
	if got := TypeAtEmptyPrompt(context.Background(), s2.client(), step, clock2); got.Outcome != TypeRefused || got.Reason != "unrecognized" || got.Unmatched != want {
		t.Fatalf("a Narrow step that refuses at once: %+v, want line %q", got, want)
	}
}

func TestASendReportsItsExitStatus4577(t *testing.T) {
	for name, c := range map[string]struct {
		send func() orcaterm.Result
		code *int
	}{
		"accepted": {func() orcaterm.Result { return (&scriptOrca{}).run(context.Background(), []string{"terminal", "send"}) }, intp4577(0)},
		"refused": {func() orcaterm.Result {
			return orcaterm.Result{Code: 1, Stdout: `{"ok":false,"error":{"code":"terminal_busy"}}`}
		}, intp4577(1)},
		"killed":      {func() orcaterm.Result { return orcaterm.Result{Code: 1, Killed: true} }, nil},
		"exec failed": {func() orcaterm.Result { return orcaterm.Result{Code: 1, ExecFailed: true} }, nil},
		"exit 3":      {func() orcaterm.Result { return orcaterm.Result{Code: 3} }, intp4577(3)},
	} {
		t.Run(name, func(t *testing.T) {
			s := &scriptOrca{screens: [][]string{idleScreen}, listFn: oneTerm("/w/claude")}
			run := func(ctx context.Context, argv []string) orcaterm.Result {
				if argv[0] == "terminal" && argv[1] == "send" {
					return c.send()
				}
				return s.run(ctx, argv)
			}
			clock, _ := stepClock(time.Minute)
			got := TypeAtEmptyPrompt(context.Background(), orcaterm.NewClient(orcaterm.Guard(run)), clearStep(), clock)
			if (got.ExitCode == nil) != (c.code == nil) || got.ExitCode != nil && *got.ExitCode != *c.code {
				t.Fatalf("exit code %v, want %v (%+v)", deref4577(got.ExitCode), deref4577(c.code), got)
			}
		})
	}
}

// The unmatched line rides on the input result for the reset's own record, and `orca terminal input --json` never
// prints it.
func TestTheInputResultNeverMarshalsTheUnmatchedLine4577(t *testing.T) {
	r := tp.Unrecognized
	raw, err := json.Marshal(tp.InputResult{Contract: tp.InputContract, Input: tp.InputUnknown, Reason: &r, Unmatched: "XYZZY row"})
	if err != nil || strings.Contains(string(raw), "XYZZY") || strings.Contains(string(raw), "nmatched") {
		t.Fatalf("%s %v", raw, err)
	}
	screen := unknownRowScreen4577()
	p := probed{now: time.Now()}
	s := &scriptOrca{screens: [][]string{screen}, listFn: oneTerm("/w/claude")}
	terms, _ := s.client().List(context.Background())
	sc := s.client().ReadScreen(context.Background(), "term_c")
	p.read(terms[0], sc, orcaterm.Classify(terms[0], sc, time.Now()))
	res := buildInput(p)
	if res.Reason == nil || *res.Reason != tp.Unrecognized || res.Unmatched == "" || res.Unmatched != orcaterm.UnmatchedLine(screen, "claude") {
		t.Fatalf("an unrecognized read names the line for the local record: %+v (unmatched %q)", res, res.Unmatched)
	}
	// cli#4786: the same read places the line, from the same screen, and the place holds none of its text.
	if want := orcaterm.UnmatchedWhere(screen, "claude"); want == "" || res.UnmatchedWhere != want || strings.Contains(res.UnmatchedWhere, "XYZZY") {
		t.Fatalf("the place: %q, want %q and no screen text", res.UnmatchedWhere, want)
	}
	// No screen read: no line, no place, and no panic.
	if none := buildInput(probed{now: time.Now()}); none.UnmatchedWhere != "" || none.Unmatched != "" {
		t.Fatalf("no screen names no place: %+v", none)
	}
}

func intp4577(n int) *int { return &n }

func deref4577(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}
