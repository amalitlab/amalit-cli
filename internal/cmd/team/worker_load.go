package team

// `team worker load` — one worker's open-task load as the matcher reads it (cli#3894 over
// hadron-server#6500, #6113): the load (the sum of its open tasks' weights), the limit and the
// waiting-task weight it counts under, and each open task's weight with the server's reason. A
// read-only preview: the server computes every number, and nothing is assigned or refused by it.

import (
	"fmt"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// workerLoadDTO is the stable --json shape. Field names are the server's (hasRoom keeps the
// server's name; the text calls it "room").
type workerLoadDTO struct {
	AppID                  string              `json:"appId"`
	WorkerID               string              `json:"workerId"`
	AsOf                   string              `json:"asOf"`
	Load                   float64             `json:"load"`
	OpenTaskCount          int                 `json:"openTaskCount"`
	OpenTaskLimit          int                 `json:"openTaskLimit"`
	WaitingTaskWeight      float64             `json:"waitingTaskWeight"`
	HoldsSessionEndingTask bool                `json:"holdsSessionEndingTask"`
	HasRoom                bool                `json:"hasRoom"`
	Tasks                  []workerLoadTaskDTO `json:"tasks"`
}

type workerLoadTaskDTO struct {
	TaskID string  `json:"taskId"`
	Handle *string `json:"handle"`
	Status string  `json:"status"`
	Weight float64 `json:"weight"`
	Reason string  `json:"reason"`
}

func newCmdWorkerLoad(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "load <worker>",
		Short: "Show one worker's open-task load as the matcher reads it",
		Long: `Show how much work one worker holds, as the matcher counts it: the load (the
sum of its open tasks' weights: 1 for each, the waiting-task weight for a task
that only waits on an open child), the limit it is counted against, the weight
a waiting task counts, and each open task with its weight and the reason the
server gives ("waiting: 2 open children", never a child's title).

ROOM is the matcher's room test and nothing more: no session-ending task held,
and the load below the limit. It does NOT promise a match: a worker also has
to be available and have a model family, so a stalled worker can have room.
It is not "free for work". When the worker holds a task that ends its
session, that is printed too, because "load 0.25 of 1, no room" otherwise
looks wrong.

The limit and the weight shown are those of the Agent the worker's open
session is bound under, else its own, so they can differ from ` + "`agent get`" + `
on the worker's own Agent.

<worker> is a name, an id or a worker URN, resolved by the server within the
App (--app, the App context or the worktree binding). A worker outside the
App, or a retired one, is refused WORKER_NOT_FOUND (exit 4); an App you may
not read answers exactly like one that does not exist, APP_NOT_FOUND (exit
4). --json carries the server's code as error.serverCode.

Needs server ` + api.WaitingTaskWeightServerFloor + ` or later (the day it merged); an older server
refuses the query as an unknown field (exit 2).`,
		Example: `  amalit team worker load Iris --app acme.com:eng-team
  amalit team worker load Iris --app acme.com:eng-team --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			worker := args[0]
			if worker == "" {
				return exitcode.Newf(exitcode.Usage, "name the worker: a name, an id or a worker URN")
			}
			b, err := readBindingOrNilWithApp(ctx, f)
			if err != nil {
				return err
			}
			scope, err := resolveTeamAppScope(ctx, f, b)
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			resp, err := gen.TeamWorkerLoad(ctx, client, scope.Ref, worker)
			if err != nil {
				if api.IsFrameworkValidationOnlyFor(err, "teamWorkerLoad") {
					return exitcode.Newf(exitcode.Usage, "this server does not have the worker-load preview yet (it needs server %s or later)", api.WaitingTaskWeightServerFloor)
				}
				return api.MapErrorKeepingCode(err)
			}
			l := resp.TeamWorkerLoad
			if l == nil {
				return exitcode.Newf(exitcode.Error, "the server returned no load (teamWorkerLoad was null)")
			}
			dto := workerLoadDTO{
				AppID: l.AppId, WorkerID: l.WorkerId, AsOf: l.AsOf, Load: l.Load, OpenTaskCount: l.OpenTaskCount,
				OpenTaskLimit: l.OpenTaskLimit, WaitingTaskWeight: l.WaitingTaskWeight,
				HoldsSessionEndingTask: l.HoldsSessionEndingTask, HasRoom: l.HasRoom, Tasks: []workerLoadTaskDTO{},
			}
			for _, t := range l.Tasks {
				dto.Tasks = append(dto.Tasks, workerLoadTaskDTO{TaskID: t.TaskId, Handle: t.Handle, Status: t.Status, Weight: t.Weight, Reason: t.Reason})
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return renderWorkerLoad(w, dto) })
		},
	}
	return cmd
}

// loadNumber prints a weight or a load as served, shortest exact form ("1", "0.25", "1.255"),
// the same spelling `agent get` uses for the weight; nothing is rounded.
func loadNumber(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func renderWorkerLoad(w io.Writer, d workerLoadDTO) error {
	room := "no"
	if d.HasRoom {
		room = "yes"
	}
	if _, err := fmt.Fprintf(w, "worker %s   as of %s\nload %s of %d   open tasks %d   waiting-task weight %s   room: %s\n",
		output.SafeCell(d.WorkerID), output.SafeCell(d.AsOf), loadNumber(d.Load), d.OpenTaskLimit, d.OpenTaskCount, loadNumber(d.WaitingTaskWeight), room); err != nil {
		return err
	}
	if d.HoldsSessionEndingTask {
		if _, err := fmt.Fprintln(w, "holds a task that ends its session: no room whatever the load"); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(w, "room is the matcher's room test only; it does not promise a match"); err != nil {
		return err
	}
	if len(d.Tasks) == 0 {
		return nil
	}
	t := output.NewTable(w, "TASK", "STATUS", "WEIGHT", "REASON")
	for _, task := range d.Tasks {
		t.Row(output.SafeCell(taskCellHandle(task)), output.SafeCell(task.Status), loadNumber(task.Weight), output.SafeCell(task.Reason))
	}
	return t.Flush()
}

func taskCellHandle(t workerLoadTaskDTO) string {
	if t.Handle != nil && *t.Handle != "" {
		return *t.Handle
	}
	return t.TaskID
}
