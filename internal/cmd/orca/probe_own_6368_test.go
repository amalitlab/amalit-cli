package orca

import (
	"context"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
	tp "github.com/hadron-memory/hadron-cli/internal/terminalprobe"
)

// hadron-cli#6368: ReadWorkerInput is `orca terminal input <worker-id>` as a function: a busy screen with an empty
// box reads empty (the ordinary self-reset), a draft reads draft, and the probe's own errors come back coded.
func TestReadWorkerInput6368(t *testing.T) {
	for name, c := range map[string]struct {
		screen []string
		want   tp.Input
	}{
		"busy screen, empty box": {busyScreen, tp.InputEmpty},
		"idle, empty box":        {idleScreen, tp.InputEmpty},
		"a draft":                {draftScreen, tp.InputDraft},
		"a menu":                 {menuScreen, tp.InputMenu},
		"unrecognized":           {oddScreen, tp.InputUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.joshua(c.screen)
			res, err := readWorkerInput(context.Background(), r.f, r.env, "w_j", "")
			if err != nil || res.Input != c.want {
				t.Fatalf("want %s, got %+v, %v", c.want, res, err)
			}
		})
	}
}

func TestReadWorkerInputNoTerminalIsExit4And10WhenOrcaIsDown6368(t *testing.T) {
	r := newRig(t) // the worker exists, no terminal is bound to it
	if _, err := readWorkerInput(context.Background(), r.f, r.env, "w_j", ""); exitcode.FromError(err) != exitcode.NotFound {
		t.Fatalf("no terminal: want exit 4, got %v", err)
	}
	r.env.Orca = func(context.Context, []string) orcaterm.Result { return orcaterm.Result{Code: 1} }
	if _, err := readWorkerInput(context.Background(), r.f, r.env, "w_j", ""); exitcode.FromError(err) != exitcode.OrcaUnreachable {
		t.Fatalf("Orca down: want exit 10, got %v", err)
	}
}

// Charles's QA on #3974: on a host whose terminals belong to several Apps the read must not need --app; the worker's
// own App (from its binding) decides.
func TestReadWorkerInputUsesTheWorkersOwnAppOnAMultiAppHost6368(t *testing.T) {
	r := newRig(t)
	r.joshua(idleScreen)
	r.ada(idleScreen)
	r.f.AppFlag = ""
	r.env.BoundAt = func(_ context.Context, wt string) (Bound, bool) {
		switch wt {
		case "/w/joshua":
			return Bound{WorkerID: "w_j", WorkerName: "Joshua", AppID: "app1"}, true
		case "/w/ada":
			return Bound{WorkerID: "w_a", WorkerName: "Ada", AppID: "app2"}, true
		}
		return Bound{}, false
	}
	if _, err := readWorkerInput(context.Background(), r.f, r.env, "w_j", ""); exitcode.FromError(err) != exitcode.Usage {
		t.Fatalf("with no App known the host is ambiguous (exit 2), got %v", err)
	}
	res, err := readWorkerInput(context.Background(), r.f, r.env, "w_j", "app1")
	if err != nil || res.Input != tp.InputEmpty {
		t.Fatalf("the worker's own App resolves it: %+v, %v", res, err)
	}
}
