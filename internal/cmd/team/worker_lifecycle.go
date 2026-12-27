package team

// `team worker lifecycle <worker> [--set LONG_LIVED|SHORT_LIVED | --clear]` (cli#3710 over hadron-server#6211 / #7976):
// show a worker's own lifecycle, set it, or clear it so the worker follows its Agent again. Built on the leave-alone
// command's shape and refusals. The server judges who may and what the setting means; the CLI checks only that at most
// one of --set and --clear is given and that the value is one of the two it can name.

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/instruction"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// workerLifecycleDTO is the --json shape. Every key is always present. lifecycleOverride null means the worker follows
// its Agent, or (on a show) that its working state is not visible to you; the server's answer to a write is exact, so
// there null is "follows its Agent". lifecycle (the effective value) is null on a show unless the worker's own is set:
// a masked null is never read as "follows the Agent".
type workerLifecycleDTO struct {
	WorkerID          string  `json:"workerId"`
	LifecycleOverride *string `json:"lifecycleOverride"`
	AgentLifecycle    *string `json:"agentLifecycle"`
	Lifecycle         *string `json:"lifecycle"`
}

func newCmdWorkerLifecycle(f *cmdutil.Factory) *cobra.Command {
	var set string
	var clearOwn bool
	var rawInstruction string
	c := &cobra.Command{
		Use:   "lifecycle <worker> [--set LONG_LIVED|SHORT_LIVED | --clear]",
		Short: "Show, set or clear a worker's own lifecycle",
		Long: `Show a worker's own lifecycle, or set or clear it as the App manager. A worker's
lifecycle says whether the worker runs: LONG_LIVED, its process should always
run; SHORT_LIVED, only while it is the assignee of a pending or started task.
A worker with its own lifecycle follows that instead of its Agent's for whether
it runs, when its session ends at its last task and what a start applies. The
context cap and reset-after-task still follow the Agent.

With neither --set nor --clear the command reads and changes nothing. To
change it, give exactly one of --set <LONG_LIVED|SHORT_LIVED> or --clear;
--clear takes the worker's own value away so it follows its Agent again. A
write starts, stops and ends nothing by itself: the host's next desired-state
read, the next task end and the next start act on the new value. Setting the
value the worker already has writes nothing and succeeds.

--json prints workerId, lifecycleOverride, agentLifecycle and lifecycle (the
effective one), every key always present. On a show a null lifecycleOverride
means the worker follows its Agent or you may not see its working state, and
lifecycle is then null too: it is never guessed. A write's answer comes from the
server and is exact. Exit codes: 8 not permitted (you do not manage the
App), 4 no such worker, 5 worker retired, 2 bad input. Fix the input or ask the
App manager; nothing is retried.

A worker id or URN is resolved by the server; a name needs --app, the App
context or this worktree's binding. Needs a server from 2026-12-22 or later;
an older one refuses the read and the write by validation (exit 2) and nothing
changes.

` + s3InstructionHelp,
		Example: "  amalit team worker lifecycle Iris --app acme.com:eng\n  amalit team worker lifecycle Iris --set SHORT_LIVED --app acme.com:eng\n  amalit team worker lifecycle Iris --clear --app acme.com:eng --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			setting := cmd.Flags().Changed("set")
			clearing := cmd.Flags().Changed("clear")
			if clearing && !clearOwn {
				return exitcode.Newf(exitcode.Usage, "--clear takes no value other than true; omit it to read")
			}
			if setting && clearing {
				return exitcode.Newf(exitcode.Usage, "pass exactly one of --set or --clear")
			}
			reading := !setting && !clearing
			if reading && cmd.Flags().Changed("instruction") {
				return exitcode.Newf(exitcode.Usage, "--instruction requires --set or --clear")
			}
			if strings.TrimSpace(args[0]) == "" {
				return exitcode.Newf(exitcode.Usage, "worker reference must not be empty")
			}
			var value *gen.AgentLifecycle
			if setting {
				switch v := gen.AgentLifecycle(strings.ToUpper(strings.TrimSpace(set))); v {
				case gen.AgentLifecycleLongLived, gen.AgentLifecycleShortLived:
					value = &v
				default:
					return exitcode.Newf(exitcode.Usage, "--set takes LONG_LIVED or SHORT_LIVED; the value given is not shown")
				}
			}
			var claim *gen.ActInstructionInput
			var err error
			if cmd.Flags().Changed("instruction") {
				claim, err = parseInstruction(rawInstruction)
				if err != nil {
					return err
				}
			}
			// The server resolves a direct worker reference's App; never infer it from ambient scope. This helper
			// snapshots before any lookup.
			instructed := BeginServerTargetInstructedWrite(f)(cmd.Context())
			ctx := cmd.Context()
			direct := cmdutil.IsEntityID(args[0]) || cmdutil.HasURNType(args[0], "worker")
			// A direct id or URN needs no App, and so no binding, unless an instruction will attach the binding's
			// worker session: only then is a missing worktree an error (cli#4563).
			var b *binding
			if !direct || claim != nil {
				b, err = readBindingOrNilWithApp(ctx, f)
				if err != nil {
					return err
				}
			}
			var scope appScope
			if !direct {
				scope, err = resolveTeamAppScope(ctx, f, b)
				if err != nil {
					return err
				}
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			if claim != nil {
				ctx, _, err = instructed(ctx)
				if err != nil {
					return err
				}
			}
			var appRef *string
			if !direct {
				appRef = &scope.Ref
			}
			var d workerLifecycleDTO
			if reading {
				r, err := gen.GetWorkerLifecycle(ctx, client, args[0], appRef)
				if err != nil {
					if api.IsFrameworkValidationOnlyFor(err, "lifecycleOverride") {
						return noWorkerLifecycleServer("read")
					}
					return api.MapErrorKeepingCode(err)
				}
				if r == nil || r.Worker == nil {
					return exitcode.Newf(exitcode.NotFound, "worker not found")
				}
				d = workerLifecycleDTO{WorkerID: r.Worker.Id, LifecycleOverride: lifecycleName(r.Worker.LifecycleOverride)}
				if r.Worker.Agent != nil {
					a := string(r.Worker.Agent.Lifecycle)
					d.AgentLifecycle = &a
				}
				// A masked null is not "follows its Agent": the effective value is known only from the worker's own.
				d.Lifecycle = d.LifecycleOverride
			} else {
				input := &gen.SetWorkerLifecycleInput{Worker: args[0], AppRef: appRef, Lifecycle: value}
				r, err := gen.SetWorkerLifecycle(ctx, client, input, claim)
				if err != nil {
					if api.IsFrameworkValidationOnlyFor(err, "setWorkerLifecycle") {
						return noWorkerLifecycleServer("set")
					}
					return api.MapErrorKeepingCode(err)
				}
				if r == nil || r.SetWorkerLifecycle == nil {
					return exitcode.Newf(exitcode.Error, "server returned no lifecycle result; read the worker with `team worker lifecycle` before retrying")
				}
				v := r.SetWorkerLifecycle
				eff, ag := string(v.Lifecycle), string(v.AgentLifecycle)
				d = workerLifecycleDTO{WorkerID: v.WorkerId, LifecycleOverride: lifecycleName(v.LifecycleOverride), AgentLifecycle: &ag, Lifecycle: &eff}
			}
			label := lazyAppLabel(cmd.Context(), f, scope)
			return output.Write(f.IOStreams, f.JSON, d, func(w io.Writer) error {
				if !direct {
					if _, err := fmt.Fprintf(w, "app: %s\n", label()); err != nil {
						return err
					}
				}
				own := "none (follows its Agent)"
				if d.LifecycleOverride != nil {
					own = output.SafeCell(*d.LifecycleOverride)
				} else if reading {
					own += ", or not visible to you"
				}
				effective := "unknown"
				if d.Lifecycle != nil {
					effective = output.SafeCell(*d.Lifecycle)
				}
				_, err := fmt.Fprintf(w, "worker: %s\nown lifecycle: %s\nagent lifecycle: %s\neffective lifecycle: %s\n",
					output.SafeCell(d.WorkerID), own, output.SafeCell(lifecycleOrUnknown(d.AgentLifecycle)), effective)
				return err
			})
		},
	}
	c.Flags().StringVar(&set, "set", "", "set the worker's own lifecycle: LONG_LIVED or SHORT_LIVED")
	c.Flags().BoolVar(&clearOwn, "clear", false, "clear the worker's own lifecycle so it follows its Agent")
	c.Flags().StringVar(&rawInstruction, "instruction", "", instruction.FlagUsageForServer("2026-11-15"))
	return c
}

func lifecycleName(v *gen.AgentLifecycle) *string {
	if v == nil {
		return nil
	}
	s := string(*v)
	return &s
}

func lifecycleOrUnknown(s *string) string {
	if s == nil {
		return "unknown"
	}
	return *s
}

func noWorkerLifecycleServer(verb string) error {
	return exitcode.Newf(exitcode.Usage, "this server cannot %s a worker's own lifecycle yet (it needs a server from 2026-12-22 or later); nothing was changed", verb)
}
