package team

// `team task weight <task> <weight>` (cli#4407 over hadron-server#8214; the draft rule is Proposed): set the task's
// own weight, as its current assignee. The CLI is a pass-through: the number goes to the server as typed and the
// server judges it and who may; the only refusal here is what cannot be sent at all (not a decimal number, an infinity).

import (
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// taskWeightDTO is the --json shape: the task and its warnings, plus its own weight under the server's name.
type taskWeightDTO struct {
	taskDTO
	Weight   float64          `json:"weight"`
	Warnings []taskWarningDTO `json:"warnings"`
}

func newCmdTeamTaskWeight(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "weight <taskId> <weight>",
		Short: "Set a task's own weight",
		Long: `Set the weight of a task: a number the task's Agent's weight expression may read
(as task.weight). The server judges the number and who may set it: the task's
current assignee, on a task that has not ended (TASK_NOT_ASSIGNEE, exit 8, and
TASK_ENDED, exit 5, for anyone else or a finished task). A task weighs 1 until
its assignee sets it, and returns to that when its assignee changes. The CLI
sends the number you give as a number (007 goes as 7, 1e3 as 1000) and
checks nothing but that it is a decimal number:
the server judges the value, and its refusal (BAD_USER_INPUT, exit 2) is shown
as it answers, whatever the number. The weight counts only where the Agent has
a weight expression that reads it.

A negative number needs "--" before the arguments. --json is the task with its
weight and warnings. Needs server 2026-12-23 or later; an older server refuses
the write by validation (exit 2) and nothing changes.`,
		Example: "  amalit team task weight AT0.7 2.5\n  amalit team task weight AT0.7 1 --json",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			weight, err := parseTaskWeight(args[1])
			if err != nil {
				return err
			}
			taskId, err := taskRefArg(f, args[:1])
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			ctx, sink := api.WithWarningSink(cmd.Context())
			resp, err := gen.AgentTaskSetWeight(ctx, client, taskId, weight)
			if err != nil {
				if api.IsFrameworkValidationOnlyFor(err, "setAgentTaskWeight") {
					return exitcode.Newf(exitcode.Usage, "this server cannot set a task's weight yet (it needs server %s or later); nothing was changed", api.TaskWeightServerFloor)
				}
				return mapTaskError(err)
			}
			if resp == nil || resp.SetAgentTaskWeight == nil {
				// A repeat of the same weight changes nothing, so the way to a known state is to send it again.
				return exitcode.Newf(exitcode.Error, "the server answered with no task and no error, so the outcome is unknown: run the command again (setting the same weight again changes nothing)")
			}
			v := resp.SetAgentTaskWeight
			task, err := taskDTOFromWrite(v.AgentTaskFields)
			if err != nil {
				return err
			}
			dto := taskWeightDTO{taskDTO: task, Weight: v.Weight, Warnings: taskWarningsFor(sink, "setAgentTaskWeight")}
			if err := output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "✓ task %s weight %s (%s)\n", taskRef(task.Handle, task.ID), loadNumber(dto.Weight), task.Status)
				return err
			}); err != nil {
				return err
			}
			if f.JSON {
				return nil
			}
			return writeTaskWarnings(f, dto.Warnings)
		},
	}
}

// parseTaskWeight reads the weight argument. Only what cannot go on the wire is refused: not a number, NaN and the
// infinities (JSON has no form for them). Range and decimals are the server's.
var plainDecimalRE = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

func parseTaskWeight(raw string) (float64, error) {
	raw = strings.TrimSpace(raw)
	// A plain decimal, optionally with an exponent: ParseFloat would also take hex floats, "inf" and "nan".
	if !plainDecimalRE.MatchString(raw) {
		return 0, exitcode.Newf(exitcode.Usage, "the weight must be a finite decimal number; the value given is not shown")
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, exitcode.Newf(exitcode.Usage, "the weight must be a finite decimal number; the value given is not shown")
	}
	return v, nil
}
