package orca

import (
	"context"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
	tp "github.com/hadron-memory/hadron-cli/internal/terminalprobe"
)

// ReadWorkerInput reads the prompt box of the one terminal the worker (an id) has on this host, exactly as
// `hadron orca terminal input <worker-id>` does, and returns the terminal-input@1 contract (hadron-cli#6368).
// Exported for `team session reset-context`, which reads its own worker's box before it resets. appID is the
// worker's own App from its binding ("" when it names none): it decides the App, so no --app is needed on a host
// whose terminals belong to several Apps.
//
// The error is the probe's own, already coded: exit 4 when this worker has no terminal here, exit 10 when Orca
// does not answer. A screen the probe cannot read is NOT an error: it is an InputResult with input "unknown" and a
// reason. The Orca client can list and read only; nothing is typed.
func ReadWorkerInput(ctx context.Context, f *cmdutil.Factory, workerID, appID string) (tp.InputResult, error) {
	return readWorkerInput(ctx, f, defaultEnv(f), workerID, appID)
}

func readWorkerInput(ctx context.Context, f *cmdutil.Factory, env Env, workerID, appID string) (tp.InputResult, error) {
	client := orcaterm.NewClient(orcaterm.Guard(env.Orca))
	p, err := resolveProbeIn(ctx, f, env, client, workerID, appID)
	if err != nil {
		return tp.InputResult{}, err
	}
	return buildInput(p), nil
}
