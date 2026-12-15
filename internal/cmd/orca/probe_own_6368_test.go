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
			res, err := readWorkerInput(context.Background(), r.f, r.env, "w_j")
			if err != nil || res.Input != c.want {
				t.Fatalf("want %s, got %+v, %v", c.want, res, err)
			}
		})
	}
}

func TestReadWorkerInputNoTerminalIsExit4And10WhenOrcaIsDown6368(t *testing.T) {
	r := newRig(t) // the worker exists, no terminal is bound to it
	if _, err := readWorkerInput(context.Background(), r.f, r.env, "w_j"); exitcode.FromError(err) != exitcode.NotFound {
		t.Fatalf("no terminal: want exit 4, got %v", err)
	}
	r.env.Orca = func(context.Context, []string) orcaterm.Result { return orcaterm.Result{Code: 1} }
	if _, err := readWorkerInput(context.Background(), r.f, r.env, "w_j"); exitcode.FromError(err) != exitcode.OrcaUnreachable {
		t.Fatalf("Orca down: want exit 10, got %v", err)
	}
}
