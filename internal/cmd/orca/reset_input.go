package orca

import (
	"context"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

// ReadWorkerResetInput is ReadWorkerInput for `team session reset-context` only (cli#4578 part 3): the same terminal
// lookup (exit 4 when the worker has no terminal here, exit 10 when Orca does not answer), read the narrow way
// (orcaterm.ReadForReset). `orca terminal input` and every other reader keep ReadWorkerInput and its reading.
func ReadWorkerResetInput(ctx context.Context, f *cmdutil.Factory, workerID, appID string) (tp.InputResult, error) {
	return readWorkerResetInput(ctx, f, defaultEnv(f), workerID, appID)
}

func readWorkerResetInput(ctx context.Context, f *cmdutil.Factory, env Env, workerID, appID string) (tp.InputResult, error) {
	client := orcaterm.NewClient(orcaterm.Guard(env.Orca))
	p, err := resolveProbeIn(ctx, f, env, client, workerID, appID)
	if err != nil {
		return tp.InputResult{}, err
	}
	return buildResetInput(p), nil
}

// buildResetInput is the terminal-input@1 shape for the narrow reading. It never carries the draft's text: the
// reset only needs to know a person may have typed.
func buildResetInput(p probed) tp.InputResult {
	res := tp.InputResult{Contract: tp.InputContract, Worker: p.worker, Terminal: p.terminalKey(), Input: tp.InputUnknown, CheckedAt: p.checkedAt()}
	reason := func(r orcaterm.ResetReading) { x := tp.Reason(r); res.Reason = &x }
	if p.multiple {
		reason(orcaterm.ResetReading(tp.MultipleTerminals))
		return res
	}
	_, r := orcaterm.ReadForReset(p.t, p.sc, p.now)
	switch r {
	case orcaterm.ResetReady:
		res.Input = tp.InputEmpty
	case orcaterm.ResetDraft:
		res.Input = tp.InputDraft
	case orcaterm.ResetMenu:
		res.Input = tp.InputMenu
	default:
		reason(r)
	}
	return res
}
