package orca

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// hadron-cli#4576: the post-clear step, and the lost reply.

func clearedScreen4576(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile("../../orcaterm/testdata/clear-notices-4576/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct{ Terminal struct{ Tail []string } }
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r.Result.Terminal.Tail
}

func recoveryStep(afterClear bool) TypeStep {
	return TypeStep{Handle: "term_c", Worktree: "/w/claude", Incarnation: "inc-term_c", NeedTurn: true, AfterClear: afterClear,
		Text: func(string) (string, bool) { return "RECOVER", true }}
}

// The step after the helper's own clear types on a cleared screen with its startup notices; the same screen, read by
// the ordinary step (every other typing caller), is never ready and nothing is typed.
func TestTheStepAfterTheClearTypesOnTheNoticeScreenAndTheOrdinaryStepDoesNot4576(t *testing.T) {
	for _, name := range []string{"mail-notice.json", "model-notice.json", "mail-notice-bypass.json", "model-notice-bypass.json"} {
		t.Run(name, func(t *testing.T) {
			screen := clearedScreen4576(t, name)
			s := &scriptOrca{screens: [][]string{busyScreen, screen}, listFn: oneTerm("/w/claude"), stages: []string{"submitted", "turn_started"}}
			c, _ := stepClock(time.Minute)
			if got := TypeAtEmptyPrompt(context.Background(), s.client(), recoveryStep(true), c); got.Outcome != TypeSent || len(s.sends()) != 1 {
				t.Fatalf("after the clear: want one send, got %+v %q", got, s.sends())
			}
			plain := &scriptOrca{screens: [][]string{screen}, listFn: oneTerm("/w/claude")}
			c2, _ := stepClock(time.Minute)
			if got := TypeAtEmptyPrompt(context.Background(), plain.client(), recoveryStep(false), c2); got.Outcome != TypeTimeout || len(plain.sends()) != 0 {
				t.Fatalf("the ordinary step must stay unproven: %+v %q", got, plain.sends())
			}
		})
	}
}

// Every refusal holds for the post-clear step too: a running turn, a draft and a dialog are never typed over.
func TestThePostClearStepNeverTypesOverARunningTurnADraftOrADialog4576(t *testing.T) {
	for name, c := range map[string]struct {
		screen [][]string
		want   TypeOutcome
	}{
		"running turn": {[][]string{busyScreen}, TypeTimeout},
		"draft":        {[][]string{draftScreen}, TypeDraft},
		"dialog":       {[][]string{menuScreen}, TypeBlockedDialog},
	} {
		t.Run(name, func(t *testing.T) {
			s := &scriptOrca{screens: c.screen, listFn: oneTerm("/w/claude")}
			clock, _ := stepClock(2 * time.Minute)
			got := TypeAtEmptyPrompt(context.Background(), s.client(), recoveryStep(true), clock)
			if got.Outcome != c.want || len(s.sends()) != 0 {
				t.Fatalf("want %s with nothing typed, got %+v %q", c.want, got, s.sends())
			}
		})
	}
}

// Both of reset's own refusals keep refusing the cleared-with-notices screen (cli#3890): the ordinary reading is what the
// reset command and `orca terminal context reset` use.
func TestTheContextResetCommandStillRefusesTheNoticeScreen4576(t *testing.T) {
	s := &scriptOrca{screens: [][]string{clearedScreen4576(t, "mail-notice.json")}, listFn: oneTerm("/w/claude")}
	p := probed{now: time.Now()}
	terms, _ := s.client().List(context.Background())
	sc := s.client().ReadScreen(context.Background(), "term_c")
	p.read(terms[0], sc, orcaterm.Classify(terms[0], sc, time.Now()))
	if r := resetRefusal(p); r == nil {
		t.Fatal("orca terminal context reset must still refuse this screen")
	}
}

// How the clear's call ended decides what the step reports.
func TestALostReplyIsUnconfirmedAndARefusalIsNotStarted4576(t *testing.T) {
	for name, c := range map[string]struct {
		send func() orcaterm.Result
		want TypeOutcome
		code string
	}{
		"killed":    {func() orcaterm.Result { return orcaterm.Result{Code: 1, Killed: true} }, TypeUnconfirmed, ""},
		"malformed": {func() orcaterm.Result { return orcaterm.Result{Stdout: "garbage"} }, TypeUnconfirmed, ""},
		"refused": {func() orcaterm.Result {
			return orcaterm.Result{Code: 1, Stdout: `{"ok":false,"error":{"code":"terminal_busy"}}`}
		}, TypeNotStarted, "terminal_busy"},
		"exec failed": {func() orcaterm.Result { return orcaterm.Result{Code: 1, ExecFailed: true} }, TypeNotStarted, "unparsable"},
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
			if got.Outcome != c.want || got.OrcaCode != c.code || got.Reply == "" {
				t.Fatalf("%+v", got)
			}
		})
	}
}

// The typing client and the reset command's client are built on the send runner, whose bound is the floor; a fake that sets
// only Orca serves both.
func TestTheSendingClientsUseTheSendRunnerWithTheFloor4576(t *testing.T) {
	if orcaSendTimeout < orcaterm.MinCallTimeout {
		t.Fatalf("send bound %s below the floor %s", orcaSendTimeout, orcaterm.MinCallTimeout)
	}
	var used string
	mk := func(tag string) orcaterm.Runner {
		return func(context.Context, []string) orcaterm.Result { used = tag; return orcaterm.Result{Code: 1} }
	}
	newTypingClient(Env{Orca: mk("read"), OrcaSend: mk("send")}).Send(context.Background(), "term_c", "x", orcaterm.SendOptions{})
	if used != "send" {
		t.Errorf("the typing client ran on %q", used)
	}
	newTypingClient(Env{Orca: mk("read")}).Send(context.Background(), "term_c", "x", orcaterm.SendOptions{})
	if used != "read" {
		t.Errorf("a fake with one runner serves both, ran on %q", used)
	}
}

// The reset command's client sends on the floor runner and reads on the short one.
func TestTheResetCommandsClientSendsOnTheSendRunnerAndReadsOnTheShortOne4576(t *testing.T) {
	var used []string
	mk := func(tag string) orcaterm.Runner {
		return func(_ context.Context, argv []string) orcaterm.Result {
			used = append(used, tag+":"+argv[1])
			return orcaterm.Result{Code: 1}
		}
	}
	c := resetClient(Env{Orca: mk("read"), OrcaSend: mk("send")})
	_, _ = c.List(context.Background())
	c.Send(context.Background(), "term_c", "x", orcaterm.SendOptions{})
	if len(used) < 2 || used[0] != "read:list" || used[len(used)-1] != "send:send" {
		t.Fatalf("%v", used)
	}
}

// `orca terminal context reset` itself (not only its client builder) sends on the send runner.
func TestTheContextResetCommandSendsOnTheSendRunner4576(t *testing.T) {
	r := newRig(t)
	r.joshua(idleScreen)
	var sendRunnerVerbs []string
	inner := r.env.Orca
	r.env.OrcaSend = func(ctx context.Context, argv []string) orcaterm.Result {
		sendRunnerVerbs = append(sendRunnerVerbs, argv[1])
		return inner(ctx, argv)
	}
	if code, out := r.reset(t, true, "Joshua", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if len(sendRunnerVerbs) != 1 || sendRunnerVerbs[0] != "send" {
		t.Fatalf("only the send goes to the send runner, got %v", sendRunnerVerbs)
	}
}
