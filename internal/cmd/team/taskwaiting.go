package team

// `team task set-waiting` / `clear-waiting` (#3916 over server #6207,
// cor:agt:050:15, exception "A task waiting on a gate"). The mark is not a
// status: the task stays STARTED. Who may, and every bound on the reason and
// the end time, is the server's to judge; the CLI keeps no copy.

import (
	"context"
	"fmt"
	"io"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// taskWaitingDTO is the --json shape of the two commands: the task and its
// warnings, plus the mark under the server's field names. Both are null when
// the task carries no mark.
type taskWaitingDTO struct {
	taskDTO
	WaitingReason *string          `json:"waitingReason"`
	WaitingUntil  *string          `json:"waitingUntil"`
	Warnings      []taskWarningDTO `json:"warnings"`
}

func newCmdTeamTaskSetWaiting(f *cmdutil.Factory) *cobra.Command {
	var reason, until string
	cmd := &cobra.Command{
		Use:   "set-waiting <taskId> --reason <text> [--until <time>]",
		Short: "Mark a started task as waiting on a gate",
		Long: `Mark a STARTED task as waiting on a gate it does not own, such as a merge
freeze. The task stays STARTED: the mark is not a status. While it is in effect
the no-progress alarm skips the task and its assignee is not marked stalled for
it; every other stall alarm still applies. Running it again replaces the reason
and the end.

The mark ends at --until, on ` + "`task clear-waiting`" + `, or when the task finishes, is
cancelled, is handed back or is reassigned. Without --until the server ends it
at the App's limit (` + "`team stall-schedule get`" + `). The server judges the reason
(an empty one is sent, and is the server's to refuse),
the end time and who may: the assignee, or whoever may assign the task
(TASK_NOT_OWNER, exit 8, for anyone else). A task not yet started is refused
(exit 5).

--json is the task with waitingReason, waitingUntil and warnings. ` + "`task get`" + `
shows the mark too; ` + "`task list`" + ` does not. Needs a server that has the waiting mark; an
older one refuses it (exit 2).`,
		Example: `  amalit team task set-waiting AT0.7 --reason "merge freeze"
  amalit team task set-waiting AT0.7 --reason "merge freeze" --until 2026-12-17T09:00:00Z`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var untilIn *string
			if cmd.Flags().Changed("until") {
				v, err := cmdutil.ParseTimeFlag("until", until)
				if err != nil {
					return err
				}
				untilIn = v
			}
			return runTaskWaiting(cmd, f, args, "setAgentTaskWaiting",
				func(ctx context.Context, client graphql.Client, taskId string) (*gen.AgentTaskFields, *string, *string, error) {
					resp, err := gen.AgentTaskSetWaiting(ctx, client, taskId, reason, untilIn)
					if err != nil || resp.SetAgentTaskWaiting == nil {
						return nil, nil, nil, err
					}
					v := resp.SetAgentTaskWaiting
					return &v.AgentTaskFields, v.WaitingReason, v.WaitingUntil, nil
				})
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why the task waits (required)")
	cmd.Flags().StringVar(&until, "until", "", "when the mark ends: RFC 3339 time with Z or an offset (default: the App's limit)")
	_ = cmd.MarkFlagRequired("reason")
	return cmd
}

func newCmdTeamTaskClearWaiting(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "clear-waiting <taskId>",
		Short: "Remove a task's waiting mark",
		Long: `Remove the waiting mark that ` + "`task set-waiting`" + ` put on a task. The
no-progress window then counts from now, or from the mark's own end if that had
passed. A task with no mark is left as it is, and that is a success. The same
callers as set-waiting: the assignee, or whoever may assign the task.

--json is the task with waitingReason and waitingUntil (both null) and
warnings. Needs a server that has the waiting mark; an older one refuses it
(exit 2).`,
		Example: "  amalit team task clear-waiting AT0.7",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTaskWaiting(cmd, f, args, "clearAgentTaskWaiting",
				func(ctx context.Context, client graphql.Client, taskId string) (*gen.AgentTaskFields, *string, *string, error) {
					resp, err := gen.AgentTaskClearWaiting(ctx, client, taskId)
					if err != nil || resp.ClearAgentTaskWaiting == nil {
						return nil, nil, nil, err
					}
					v := resp.ClearAgentTaskWaiting
					return &v.AgentTaskFields, v.WaitingReason, v.WaitingUntil, nil
				})
		},
	}
}

// runTaskWaiting is the shared run of the two commands. key is the mutation
// field, which the server's warnings are filed under.
func runTaskWaiting(cmd *cobra.Command, f *cmdutil.Factory, args []string, key string,
	call func(context.Context, graphql.Client, string) (*gen.AgentTaskFields, *string, *string, error)) error {
	taskId, err := taskRefArg(f, args)
	if err != nil {
		return err
	}
	client, err := f.GraphQLClient()
	if err != nil {
		return err
	}
	ctx, sink := api.WithWarningSink(cmd.Context())
	fields, reason, until, err := call(ctx, client, taskId)
	if err != nil {
		return mapTaskError(err)
	}
	if fields == nil {
		// No read shows the mark, so the way to a known state is to send the
		// write again: a set renews the mark, a clear with none changes nothing.
		return exitcode.Newf(exitcode.Error, "the server answered %s with no task and no error, so the outcome is unknown: run the command again (a set renews the mark, a clear of no mark changes nothing)", key)
	}
	task, err := taskDTOFromWrite(*fields)
	if err != nil {
		return err
	}
	dto := taskWaitingDTO{taskDTO: task, WaitingReason: reason, WaitingUntil: until, Warnings: taskWarningsFor(sink, key)}
	if err := output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		if key == "clearAgentTaskWaiting" && dto.WaitingUntil == nil {
			_, err := fmt.Fprintf(w, "✓ task %s has no waiting mark (%s)\n", taskRef(task.Handle, task.ID), task.Status)
			return err
		}
		if dto.WaitingUntil == nil {
			// Never claim "no mark" after a set, or "cleared" after a clear
			// that came back with one.
			_, err := fmt.Fprintf(w, "✓ task %s was marked as waiting (%s), but the server returned no end time\n", taskRef(task.Handle, task.ID), task.Status)
			return err
		}
		why := ""
		if dto.WaitingReason != nil {
			why = output.SafeLine(*dto.WaitingReason, 2048)
		}
		_, err := fmt.Fprintf(w, "✓ task %s is waiting until %s (%s): %s\n",
			taskRef(task.Handle, task.ID), output.SafeCell(*dto.WaitingUntil), task.Status, why)
		return err
	}); err != nil {
		return err
	}
	if f.JSON {
		return nil
	}
	return writeTaskWarnings(f, dto.Warnings)
}
