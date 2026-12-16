package agent

import (
	"context"
	"fmt"
	"io"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/spf13/cobra"
)

// The Agent's "edit any task" setting (cli#3990, hadron-server#5902, cor:agt:050:09).

const mayEditAnyTaskFlagUsage = "let this Agent's workers edit the title, description, tags and references of any task of the App they work in, not only of their own tasks"

// mayEditAnyTaskLong is the whole rule, shared by create and update. It names the four fields the
// server admits and promises nothing beyond them.
const mayEditAnyTaskLong = `Edit any task:
  --may-edit-any-task lets this Agent's workers edit the title, description, tags
  and references of any task, only in the App the worker works in. An edit that
  names any other field is refused whole. It never lets them assign, reassign,
  cancel, park or make ready a task, or set its priority or blockers. Off by
  default, and not inherited from a base Agent. Whoever manages the Agent sets it;
  a worker never does. From a worktree bound to a worker session the request
  carries that session and the server refuses it
  (AGENT_MANAGEMENT_WORKER_SESSION_REFUSED, exit 8), so the Agent's manager runs
  it outside a bound worktree. A binding that cannot be trusted (unreadable,
  incomplete or for another server) stops the command before anything is sent.`

// mayEditAnyTaskSince is the date of the server build that has the setting (hadron-server#6530,
// merged as 5d9fdc8c), stated once for the help of get, create and update.
const mayEditAnyTaskSince = "2026-12-15"

const (
	mayEditAnyTaskSubject = "--may-edit-any-task"
	mayEditAnyTaskRemedy  = "run it outside a bound worktree to act as yourself"
)

// mayEditAnyTaskArg is --may-edit-any-task on the wire: nil (omitted) when the flag was not
// passed, else the value as given, an explicit false included.
func mayEditAnyTaskArg(cmd *cobra.Command, v bool) *bool {
	if !cmd.Flags().Changed("may-edit-any-task") {
		return nil
	}
	return &v
}

// mayEditAnyTaskWriteContext is the context of the one write that names the setting: the bound
// worker session when this worktree is bound, the person's own when it is not, an error (exit 2,
// nothing written) when the binding cannot be trusted. The server refuses the setting only when it
// SEES a worker session, so without this a worker would be judged as the person behind it.
func mayEditAnyTaskWriteContext(ctx context.Context, f *cmdutil.Factory) (context.Context, error) {
	wctx, err := personWriteSession(ctx, f, mayEditAnyTaskSubject, mayEditAnyTaskRemedy,
		"The server refuses a worker this write; "+mayEditAnyTaskRemedy)
	if err != nil {
		return nil, err
	}
	return guardedWriteContext(ctx, wctx)
}

// writeMayEditAnyTaskLine prints the setting the SERVER returned. Nothing when it returned none:
// a write that did not send the flag, or a server without the field.
func writeMayEditAnyTaskLine(w io.Writer, v *bool) error {
	if v == nil {
		return nil
	}
	_, err := fmt.Fprintf(w, "  may edit any task: %t\n", *v)
	return err
}
