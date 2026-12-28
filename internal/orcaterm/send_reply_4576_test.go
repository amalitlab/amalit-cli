package orcaterm

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// cli#4576: how a send's call ended is told apart, and no client that can send has a bound shorter than the send's own wait.

func sendWith(res Result) Receipt {
	return NewClient(func(context.Context, []string) Result { return res }).Send(context.Background(), "term_c", "x", SendOptions{})
}

func TestASendsReplyIsClassified4576(t *testing.T) {
	ok := `{"ok":true,"result":{"send":{"accepted":true,"prompt":{"stages":["submitted","turn_started"]}}}}`
	for name, c := range map[string]struct {
		res                  Result
		class, code          string
		accepted, lost, turn bool
	}{
		"accepted":      {Result{Stdout: ok}, ReplyAccepted, "", true, false, true},
		"refused":       {Result{Code: 1, Stdout: `{"ok":false,"error":{"code":"terminal_busy"}}`}, ReplyRefused, "terminal_busy", false, false, false},
		"killed":        {Result{Code: 1, Stderr: "call exceeded 15s and was killed", Killed: true}, ReplyKilled, "unparsable", false, true, false},
		"exec failed":   {Result{Code: 1, Stderr: "call failed: x", ExecFailed: true}, ReplyExecFailed, "unparsable", false, false, false},
		"malformed":     {Result{Stdout: "not json"}, ReplyMalformed, "unparsable", false, true, false},
		"empty, exit 0": {Result{}, ReplyMalformed, "unparsable", false, true, false},
		"exit 1, no stdout (unknown flag, runtime down)": {Result{Code: 1, Stderr: "error: unknown option"}, ReplyExecFailed, "unparsable", false, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			rc := sendWith(c.res)
			if rc.Class != c.class || rc.ErrCode != c.code || rc.Accepted != c.accepted || rc.ReplyLost() != c.lost || rc.TurnStarted != c.turn {
				t.Fatalf("%+v", rc)
			}
		})
	}
}

func TestARealKilledCallIsMarkedKilledAndAMissingBinaryExecFailed4576(t *testing.T) {
	if r := ExecEnv("sleep", 50*time.Millisecond, nil)(context.Background(), []string{"5"}); !r.Killed || r.Stdout != "" {
		t.Errorf("killed at its bound: %+v", r)
	}
	if r := ExecEnv("/nonexistent/orca-4576", time.Second, nil)(context.Background(), []string{"x"}); !r.ExecFailed || r.Killed {
		t.Errorf("a binary that cannot run: %+v", r)
	}
}

func TestTheReceiptRecordsHowLongTheCallTook4576(t *testing.T) {
	rc := NewClient(func(context.Context, []string) Result { time.Sleep(20 * time.Millisecond); return Result{} }).Send(context.Background(), "t", "x", SendOptions{})
	if rc.Elapsed < 20*time.Millisecond {
		t.Errorf("elapsed %v", rc.Elapsed)
	}
}

// Every production Exec/ExecEnv whose bound is a literal shorter than MinCallTimeout is named here with its reason. A client that
// can send must not be among them: its call is killed at the bound, and the reply to a send that took longer reads as lost
// (cli#4576, cause 1). A new short client fails this test until someone has decided it cannot send.
var shortExecNoSend4576 = map[string]string{
	"internal/cmd/team/push.go":                 "team push: delivery's own sends are unobserved (no --wait-submit) and return at once",
	"internal/cmd/team/worker_find_filtered.go": "reads a terminal list",
	"internal/hostfacts/facts.go":               "reads what the host has",
	"internal/cmd/orca/status.go":               "the read runner of the orca group; sends use Env.OrcaSend (the floor)",
	"internal/cmd/orca/status_config.go":        "the read runner of host mode; sends use Env.OrcaSend (the floor)",
}

func TestNoClientThatCanSendHasABoundBelowTheFloor4576(t *testing.T) {
	root := "../.."
	fset := token.NewFileSet()
	found := map[string]bool{}
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, rerr := os.ReadFile(path)
		if rerr != nil || !strings.Contains(string(src), "Exec") {
			return rerr
		}
		f, perr := parser.ParseFile(fset, path, src, 0)
		if perr != nil {
			return perr
		}
		rel := strings.TrimPrefix(filepath.ToSlash(path), "../../")
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := ""
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				name = fn.Sel.Name
			case *ast.Ident:
				name = fn.Name
			}
			arg := 1
			if name != "Exec" && name != "ExecEnv" || len(call.Args) <= arg {
				return true
			}
			if secs, lit := literalSeconds(call.Args[arg]); lit && time.Duration(secs)*time.Second < MinCallTimeout {
				if _, allowed := shortExecNoSend4576[rel]; !allowed {
					t.Errorf("%s: a %ds bound is below MinCallTimeout (%s); a client that sends needs the floor, a reader is named in shortExecNoSend4576", rel, secs, MinCallTimeout)
				}
				found[rel] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for rel := range shortExecNoSend4576 {
		if !found[rel] {
			t.Errorf("%s is listed as a short reader but has no short bound any more: remove it from the list", rel)
		}
	}
}

// literalSeconds reads `N * time.Second` where N is an integer literal.
func literalSeconds(e ast.Expr) (int, bool) {
	b, ok := e.(*ast.BinaryExpr)
	if !ok || b.Op != token.MUL {
		return 0, false
	}
	lit, ok := b.X.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return 0, false
	}
	if sel, ok := b.Y.(*ast.SelectorExpr); !ok || sel.Sel.Name != "Second" {
		return 0, false
	}
	n, err := strconv.Atoi(lit.Value)
	return n, err == nil
}

func TestACallTheCallerCancelledIsNotKilledAtItsBound4576(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := ExecEnv("sleep", time.Minute, nil)(ctx, []string{"5"})
	if !r.Killed || r.Stdout != "" || strings.Contains(r.Stderr, "exceeded") {
		t.Errorf("a cancelled parent is a lost reply that does not blame the bound: %+v", r)
	}
	if rc := sendWith(r); !rc.ReplyLost() || rc.Class != ReplyKilled {
		t.Errorf("and it classifies as lost, not as a refusal: %+v", rc)
	}
}

// A child killed by a signal after it started (an OOM kill) may have typed: lost, never "not started".
func TestAChildKilledBySignalIsALostReply4576(t *testing.T) {
	script := filepath.Join(t.TempDir(), "orca")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nkill -9 $$\n"), 0o700); err != nil {
		t.Skip(err)
	}
	r := ExecEnv(script, time.Minute, nil)(context.Background(), []string{"x"})
	if !r.Killed || r.ExecFailed {
		t.Fatalf("%+v", r)
	}
	if rc := sendWith(r); !rc.ReplyLost() {
		t.Errorf("%+v", rc)
	}
}

func TestTheCallBoundCoversTheSubmitWaitWithMargin4576(t *testing.T) {
	if CallTimeout < time.Duration(SubmitWait)*time.Second+15*time.Second {
		t.Fatalf("CallTimeout %s leaves no margin over SubmitWait %ds", CallTimeout, SubmitWait)
	}
}
