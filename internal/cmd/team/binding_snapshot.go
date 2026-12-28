package team

import (
	"context"
	"errors"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// BindingSnapshot is the LOCAL-ONLY look at this worktree's worker-session binding that a write
// takes before a confirmation prompt and compares after it (cli#3624). It reads the binding file
// and sends no request, which is the point: the strict resolver sends a read of the session's end,
// and a prompt may be answered only before any request. The snapshot is "" for no worktree or no
// binding, and otherwise names the session, worker, App and server of the binding. An unreadable
// binding is an error (exit 2, nothing sent), so a write never starts from a binding it cannot
// read. Comparing the two snapshots catches a binding that was removed, created or replaced while
// the prompt waited; it narrows the window to the instant between the second snapshot and the
// send, and cannot close it.
func BindingSnapshot(*cmdutil.Factory) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		b, _, err := readBindingFile(ctx)
		switch {
		case errors.Is(err, errNoWorktree), err == nil && b == nil:
			return "", nil
		case err != nil:
			return "", exitcode.Newf(exitcode.Usage, "cannot read this worktree's session binding (%v), so this write cannot tell whether it is a worker's; nothing was sent", err)
		}
		return cmdutil.BindingSnapshotOf(b.SessionID, b.WorkerID, b.AppID, b.Server), nil
	}
}

// SessionCredentialBinding is the worktree's binding as the session credential's selector reads it (cli#4537): the
// session, worker, App and server it names, from the local file only. Nil for no worktree, no binding, or one that cannot be
// read: the selector then has no directory to go by, and the environment (or nothing) decides, as it always did.
func SessionCredentialBinding() func(context.Context) *sessioncred.Binding {
	return func(ctx context.Context) *sessioncred.Binding {
		b, _, err := readBindingFile(ctx)
		if err != nil || b == nil || b.SessionID == "" {
			return nil
		}
		return &sessioncred.Binding{SessionID: b.SessionID, WorkerID: b.WorkerID, AppID: b.AppID, Server: b.Server}
	}
}
