package team

// `team worker limit <worker> <n> | --clear` (cli#4407 over hadron-server#8214): set a worker's own open-task limit,
// or clear it so the worker follows its Agent. Whoever manages the App may (the door of setWorkerLifecycle); the
// server judges the number, which Agent's limit it may not exceed and who may. The CLI checks only that exactly one
// of a number or --clear is given, and that the number is a whole number it can send.

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/instruction"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// workerLimitDTO is the --json shape, the server's own names: both limits, the one that applies, and the worker's
// own (null when it follows its Agent).
type workerLimitDTO struct {
	WorkerID            string `json:"workerId"`
	AgentOpenTaskLimit  int    `json:"agentOpenTaskLimit"`
	OpenTaskLimit       int    `json:"openTaskLimit"`
	WorkerOpenTaskLimit *int   `json:"workerOpenTaskLimit"`
}

func newCmdWorkerLimit(f *cmdutil.Factory) *cobra.Command {
	var clearLimit bool
	var instructionRaw string
	cmd := &cobra.Command{
		Use:   "limit <name-or-id> (<n> | --clear) [--instruction <kind>:<ref>]",
		Short: "Set or clear a worker's own open-task limit",
		Long: `Set how many open tasks one worker may hold, below what its Agent allows, or clear
it so the worker follows its Agent again. Give exactly one of a whole number or
--clear; neither, or both, is a usage error (exit 2) before any request. The
limit the matcher applies is the lesser of the worker's own and its Agent's, so
a later lowering of the Agent's needs no rewrite here. It takes no task away
from a worker. ` + "`team worker get`" + ` shows the worker's own limit and
` + "`team worker load`" + ` shows both and the one that applies.

The server judges the number (a value above the Agent's limit is refused as
BAD_USER_INPUT, exit 2) and who may: whoever manages the App (a refusal is
exit 8). A NAME resolves within --app, the App context or the binding; an id or
worker URN needs no App. A change that changes nothing writes nothing and still
succeeds. A number that starts with "-" needs "--" before the arguments.

` + instruction.StaffingHelp("workers.staff") + `

Needs server ` + api.TaskWeightServerFloor + ` or later; an older server refuses the
write by validation (exit 2) and nothing changes.`,
		Example: `  amalit team worker limit Iris 3 --app acme.com:eng-team
  amalit team worker limit Iris --clear --app acme.com:eng-team`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			limit, err := parseWorkerLimit(args, clearLimit)
			if err != nil {
				return err
			}
			claim, instructed, err := staffingInstruction(cmd, f, instructionRaw)
			if err != nil {
				return err
			}
			w, err := workerForArg(cmd, f, args[0])
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			var got *workerLimitDTO
			if claim == nil {
				resp, e := gen.SetWorkerOpenTaskLimit(cmd.Context(), client, w.Id, limit)
				if e == nil && resp != nil && resp.SetWorkerOpenTaskLimit != nil {
					v := resp.SetWorkerOpenTaskLimit
					got = &workerLimitDTO{WorkerID: v.WorkerId, AgentOpenTaskLimit: v.AgentOpenTaskLimit, OpenTaskLimit: v.OpenTaskLimit, WorkerOpenTaskLimit: v.WorkerOpenTaskLimit}
				}
				err = e
			} else {
				ctx, _, e := instructed(cmd.Context(), w.AppId, w.AppId)
				if e != nil {
					return e
				}
				resp, e := gen.SetWorkerOpenTaskLimitInstructed(ctx, client, w.Id, limit, claim)
				if e == nil && resp != nil && resp.SetWorkerOpenTaskLimit != nil {
					v := resp.SetWorkerOpenTaskLimit
					got = &workerLimitDTO{WorkerID: v.WorkerId, AgentOpenTaskLimit: v.AgentOpenTaskLimit, OpenTaskLimit: v.OpenTaskLimit, WorkerOpenTaskLimit: v.WorkerOpenTaskLimit}
				}
				err = e
			}
			if err != nil {
				if api.IsFrameworkValidationOnlyFor(err, "setWorkerOpenTaskLimit") {
					return exitcode.Newf(exitcode.Usage, "this server cannot set a worker's open-task limit yet (it needs server %s or later); nothing was changed", api.TaskWeightServerFloor)
				}
				return api.MapErrorKeepingCode(err)
			}
			if got == nil {
				return exitcode.Newf(exitcode.Error, "the server answered with no limit and no error, so the outcome is unknown: run `team worker get` to read it, or run the command again (the same limit again changes nothing)")
			}
			return output.Write(f.IOStreams, f.JSON, *got, func(out io.Writer) error {
				own := "-"
				if got.WorkerOpenTaskLimit != nil {
					own = strconv.Itoa(*got.WorkerOpenTaskLimit)
				}
				_, err := fmt.Fprintf(out, "✓ worker %s open-task limit: own %s, agent %d, applies %d\n", output.SafeCell(w.DisplayName), own, got.AgentOpenTaskLimit, got.OpenTaskLimit)
				return err
			})
		},
	}
	cmd.Flags().BoolVar(&clearLimit, "clear", false, "clear the worker's own limit so it follows its Agent (instead of a number)")
	cmd.Flags().StringVar(&instructionRaw, "instruction", "", instruction.StaffingFlagUsage)
	return cmd
}

// parseWorkerLimit returns the value to send: a pointer to the number, or nil for --clear (sent as an explicit
// null: the server requires the field). Exactly one of the two. The range is the server's.
func parseWorkerLimit(args []string, clearLimit bool) (*int, error) {
	switch {
	case clearLimit && len(args) == 2:
		return nil, exitcode.Newf(exitcode.Usage, "give a number or --clear, not both")
	case clearLimit:
		return nil, nil
	case len(args) != 2:
		return nil, exitcode.Newf(exitcode.Usage, "give a whole number or --clear")
	}
	n, err := strconv.ParseInt(strings.TrimSpace(args[1]), 10, 32)
	if err != nil {
		return nil, exitcode.Newf(exitcode.Usage, "the limit must be a whole number; the value given is not shown")
	}
	v := int(n)
	return &v, nil
}
