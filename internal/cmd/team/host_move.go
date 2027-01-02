package team

// `team host move` (hadron-cli#3784): move a worker with an open session to
// another host and resume that same session there. The order rule and every
// refusal live in internal/hostmove; this file is what each step does on the
// platform and on the machine. Every request is the signed-in person's, sent
// without the worker session, as for the other manager writes.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostfacts"
	"github.com/amalitlab/amalit-cli/v2/internal/hostmove"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/terminalstatus"
)

// A --from host that takes its workers from the platform (no --config there) is
// hadron-cli#3790; host_move_back.go holds what only that case does.

// hostMoveDTO is move's --json. receipt is null on the target half.
type hostMoveDTO struct {
	Phase     string            `json:"phase"`
	WorkerID  string            `json:"workerId"`
	SessionID string            `json:"sessionId"`
	From      string            `json:"from"`
	To        string            `json:"to"`
	Receipt   *hostmove.Receipt `json:"receipt"`
	Worktree  *string           `json:"worktree"`
	Launched  bool              `json:"launched"`
}

// Test seams: the parts of a move that touch this machine's processes and Orca.
var (
	hostMovePlatform = runtime.GOOS
	// hostMovePlatformPollers are this user's running `team host run` with no --config.
	hostMovePlatformPollers = func() ([]int, error) {
		found, err := runningHostPollers(DoctorProcRoot)
		if err != nil {
			return nil, err
		}
		pids := []int{}
		for _, p := range found {
			if p.NoConfig {
				pids = append(pids, p.PID)
			}
		}
		return pids, nil
	}
	// hostMoveCensus is one census, as hostMoveOwners is: a step of the move takes
	// either through censusAgain.
	hostMoveCensus = func(ctx context.Context, dir string) (int, error) {
		o, err := hostpoller.ProbeWorktreeAgents(ctx, dir)
		if err != nil {
			return 0, err
		}
		return len(o.PIDs), nil
	}
	hostMoveCallerInside = func(dir string) (bool, error) { return callerRunsIn(dir) }
	hostMoveStop         = func(ctx context.Context, dir string) error {
		stops, err := hostpoller.ExecHost{}.StopAgents(ctx, dir, func() (func(), bool) {
			release, lerr := delivery.LockBinding(dir, 5*time.Second)
			if lerr != nil {
				return nil, false
			}
			return release, true
		})
		if err != nil {
			return err
		}
		return moveStopError(stops)
	}
	hostMoveLaunch = func(ctx context.Context, cfg *hostpoller.Config, spec hostpoller.OrcaLaunchSpec) error {
		_, err := orcaLaunchFunc(cfg)(ctx, spec)
		return err
	}
	// hostMoveAccounts resolves a platform target's account, as its poller does.
	hostMoveAccounts = hostpoller.PlatformAccountLookup
	hostMovePoll     = 2 * time.Second
	hostMoveOwners   = hostpoller.WorktreeAgentTerminals
	// hostMoveAtShell reports whether only its own shell runs in front in a terminal.
	hostMoveAtShell = hostpoller.TerminalAtShell
)

// moveStopError is the error a move's stop returns for the first process that was not stopped. It goes to the operator's own terminal,
// never to the server, so it carries the host-only text with the rendered command line (cli#4809).
func moveStopError(stops []hostpoller.AgentStop) error {
	for _, s := range stops {
		if !s.Stopped {
			return fmt.Errorf("an agent process in the worktree was not stopped: %s", output.SafeLine(s.HostText(), 300))
		}
	}
	return nil
}

// A census is refused when a process starts or ends under it, so a move takes a
// refused one again before it gives up (hadron-cli#3949): as often, and with the
// same pause, as the relaunch loop.
const (
	moveCensuses    = 3
	moveCensusPause = 20 * time.Millisecond
)

// censusAgain takes a whole new census after each refused one, whatever refused
// it, up to moveCensuses. Nothing of a refused one is used. None is started once
// ctx is done; one that completes still counts.
func censusAgain[T any](ctx context.Context, dir string, take func(context.Context, string) (T, error)) (T, error) {
	var none T
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return none, err
		}
		got, err := take(ctx, dir)
		if err == nil {
			return got, nil
		}
		if n == moveCensuses {
			return none, err
		}
		select {
		case <-ctx.Done(): // the check above decides, as both may be ready
		case <-time.After(moveCensusPause):
		}
	}
}

func moveCensus(ctx context.Context, dir string) (int, error) {
	return censusAgain(ctx, dir, hostMoveCensus)
}

type hostMoveOptions struct {
	from, to, config, workdir, fromWorkdir string
	repo, baseBranch, branch, receipt      string
	receiptOut                             string
	idleTimeout, bindTimeout, opTimeout    time.Duration
	reportTimeout, reportFor               time.Duration
	yes                                    bool
}

func newCmdTeamHostMove(f *cmdutil.Factory) *cobra.Command {
	var o hostMoveOptions
	cmd := &cobra.Command{
		Use:   "move <worker> --from <host-id> --to <host-id> [--config <host.yaml>] [--receipt <file|json>]",
		Short: "Move a worker with an open session to another host",
		Long: `Move a worker to another host and resume the SAME worker session there.
The worker is never ended or restarted: this issues no worker.start and no
worker.end.

Run it twice, once on each host, with that host's own --config. A host that
takes its workers from the platform (` + "`team host run`" + ` with no --config) has
none: leave --config out there, as a --from host (JOINED SOURCE below) or as a
--to host (PLATFORM TARGET below).

1. ON THE --from HOST (no --receipt). In order: waits until the source agent
   is idle; creates the worktree on the target; marks the worker leave-alone,
   so no host relaunches it; assigns the target (one that does not have the
   worker yet is waited for until it registers the worker, and only then given
   the worktree; PLATFORM TARGET below); checks the agent is still idle and
   stops it; checks that no agent is left in the worktree; and closes the
   stopped agent's terminal if its last screen is still up there, which this
   host would report as a locked agent. A terminal that shows a shell prompt is
   left open, and one in which anything but its own shell runs is never closed:
   the run then fails (exit 5). Only then does it print a receipt. An agent that is not idle before the first write changes
   nothing.
   This host STAYS assigned, with its agent stopped and the mark set, until the
   target run takes over: a host reports only the workers it is assigned, and
   the target needs its report. Keep its health sweep running until then.
   A run that stops nothing takes the target assignment off again, then its own
   mark, unless the target had the worker before the run: then both stay.
   While a move's mark stands and a host besides --from and --to has the
   worker, a source run is refused (exit 5): finish that move, or take the
   worker off every other host and only then clear the mark. With several other
   hosts, all but the one to finish on come off first. This holds with and
   without --config. It is checked before the first write and again before
   later ones. A run refused late, for a move that appeared while it waited,
   can have asked for a worktree; it changes no assignment or mark.
   A target that already had the worker keeps its own assignment: its family,
   model, effort, account profile and worktree. Only --workdir changes its
   worktree, and that change stays if the run fails.
2. ON THE --to HOST, with --receipt. Waits for a new terminal report from the
   source host saying no agent runs there (--report-timeout; a report that
   shows an agent, or none in time, refuses); removes the source assignment;
   clears the mark the first run set; launches the worker's agent in the target
   worktree, which resumes its own session; and waits until the worktree is
   bound to it. A mark someone else set is left as it is, and the run says so.
   Only one such run works in a worktree at a time. A binding of this session
   an earlier move left there is replaced. If the agent already runs there, the
   run launches nothing and succeeds.

Clearing a mark takes a read and then a write, so a mark anyone writes
between a run's read of the mark and its clear is cleared too. Likewise the
source run reads the target's own assignment again before it touches the
source, and stops if that was removed or changed; removing or changing the
target's assignment after that read is not seen. A run that stops on a removal
clears its mark only while the source is still assigned; otherwise the mark
stays and the message says how to restore the assignment under it.

The second run launches nothing without the first run's receipt. With --config
on --from, that host's health sweep must be running and its host.yaml must list
the worker; the first run checks a report arrives before it changes anything.

A run that fails is safe to run again. A target run that failed after removing
the source assignment is run again on the same machine, which kept the report
it accepted. To give the move up instead, use ` + "`team host unassign <worker> --host <to>`" + `
and only then ` + "`team worker leave-alone <worker> --off`" + `. A receipt from an
older release, whose source run removed the source assignment itself, is
refused, naming the steps to go on. A target run that launched the
agent but saw no binding in time still prints its --json record
("launched": true) before it exits 5.

JOINED SOURCE (--from run without --config). Such a host's poller sends no
report for an idle worker, so the first run sends them. This machine must hold
the host credential ` + "`team host join`" + ` stored for --from. The order is the one
above, but after printing the receipt (--json: its one document) the run KEEPS
RUNNING: it reports the empty worktree with the host's key until the worker is
no longer assigned to --from, or --report-for passes (exit 5). Run the target
step while it does. It then removes the session binding in the worktree the
worker left; a --config source leaves its own there. If it ends without a
takeover, run it again or give the move up as above.

PLATFORM TARGET (--to run with --receipt and without --config). This machine
must hold the host credential ` + "`team host join`" + ` stored for --to. The worktree
comes from the worker's assignment there and Orca's lists, and the launch from
that assignment's family, model, effort and account, as that host's own poller
would run it. Such a host registers a worker only once it is assigned there,
from its next check-in (so does any host while the staffing source is SERVER).
So the source run, of either kind, refuses before any write a worker that is
assigned to --to but that --to has not registered since: run it again after
the next check-in. A worker not assigned to --to is assigned by the source run,
under the leave-alone mark, which then waits for --to to register it
(--timeout) and only then creates the worktree there; if it never does, nothing
is stopped and the run takes its assignment off again, then its mark.

Needs: Linux; an App whose staffing source is SERVER (under HOST, removing an
assignment would not stop the source from running the worker); both hosts
registered with the App; the worker listed in each --config given, with a
launcher_profile on the target; and App management for the assignment and
leave-alone writes.
A --config given must be the one its host is registered with, as --from or
--to. A --from run with --config is refused before anything changes when the
host takes its workers from the platform (judged from the --config poller's
state file and this user's running pollers, and refused too when the running
processes cannot be listed): run it without --config.
The source agent is stopped only when it is proven idle: every agent terminal
in its worktree idle with an empty composer, and every agent process there the
foreground process of one of those Orca terminals. An agent started outside
Orca, or detached from its terminal, is never stopped: end it yourself and run
the step again.
The session must be open. A session no longer live is given a resume claim
just before the launch; it lasts 60 seconds, so if the agent binds later than
that, write another (` + "`amalit team session resume-claim --session <id>`" + `).

--repo is needed unless the target host's latest registration lists --workdir,
which needs the host to have the worker. Without it such a run is refused before
anything is changed. With it a worktree that registration does not list is
created before the agent is stopped, and one it lists is used as it is; --branch
defaults to <worker name>/<last part of --workdir>. A host that runs from a
host.yaml lists the worktrees it finds on disk at each check-in, and one that
takes its workers from the platform those Orca lists. Either can be out of date
by the time of the --to run, which checks the directory itself before it
launches the agent.

Exit codes: 2 usage (including no --yes off a terminal); 4 not found, or this
is not the host named; 5 the platform or a host is not in a state the move can
act on (agent busy or still running, session ended); 6 the prompt was declined, or a --from run was interrupted;
1 a step failed.`,
		Example: `  # on orca1, the host the worker leaves
  amalit team host move Jonas --from orca1 --to m1 --config host.yaml \
    --repo amalitlab/hadron-cli --receipt-out jonas-move.json
  # copy jonas-move.json to m1, then on m1
  amalit team host move Jonas --from orca1 --to m1 --config host.yaml --receipt jonas-move.json
  # back again: m1 takes its workers from the platform, so no --config there
  amalit team host move Jonas --from m1 --to orca1 --repo amalitlab/hadron-cli \
    --receipt-out jonas-back.json
  # while that runs, on orca1
  amalit team host move Jonas --from m1 --to orca1 --config host.yaml --receipt jonas-back.json
  # to a host that takes its workers from the platform: no --config on it
  amalit team host move Jonas --from orca1 --to m1 --config host.yaml \
    --repo amalitlab/hadron-cli --receipt-out jonas-move.json
  # copy jonas-move.json to m1, then on m1
  amalit team host move Jonas --from orca1 --to m1 --receipt jonas-move.json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runHostMove(cmd, f, strings.TrimSpace(args[0]), o)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&o.from, "from", "", "id of the host the worker leaves (required)")
	fl.StringVar(&o.to, "to", "", "id of the host the worker moves to (required)")
	fl.StringVar(&o.config, "config", "", "this machine's host.yaml; leave it out on a host that runs without one")
	fl.StringVar(&o.workdir, "workdir", "", "worktree name on the target (default: the one it already has there, else the name on the source)")
	fl.StringVar(&o.fromWorkdir, "from-workdir", "", "worktree name on the source, where an older release's source run removed its assignment")
	fl.StringVar(&o.repo, "repo", "", "repo to create the target worktree from (source run)")
	fl.StringVar(&o.baseBranch, "base-branch", "main", "branch the target worktree starts from (source run)")
	fl.StringVar(&o.branch, "branch", "", "branch of the target worktree (source run; default <worker name>/<name>)")
	fl.StringVar(&o.receipt, "receipt", "", "the source run's receipt, as a file or its JSON (target run)")
	fl.StringVar(&o.receiptOut, "receipt-out", "", "also write the receipt to this file (source run)")
	fl.DurationVar(&o.idleTimeout, "idle-timeout", 10*time.Minute, "how long to wait for the source agent to be idle")
	fl.DurationVar(&o.reportTimeout, "report-timeout", 5*time.Minute, "how long to wait for a new terminal report from the source host")
	fl.DurationVar(&o.reportFor, "report-for", 30*time.Minute, "how long a source run without --config reports while waiting for the target run")
	fl.DurationVar(&o.opTimeout, "timeout", 2*time.Minute, "how long to wait for the target host to register the worker it was assigned, and then again to create the worktree")
	fl.DurationVar(&o.bindTimeout, "bind-timeout", 3*time.Minute, "how long to wait for the launched agent to resume the session")
	fl.BoolVarP(&o.yes, "yes", "y", false, "do not ask before stopping the source agent or launching")
	return cmd
}

func runHostMove(cmd *cobra.Command, f *cmdutil.Factory, workerRef string, o hostMoveOptions) error {
	o.from, o.to = strings.TrimSpace(o.from), strings.TrimSpace(o.to)
	o.workdir, o.fromWorkdir = strings.TrimSpace(o.workdir), strings.TrimSpace(o.fromWorkdir)
	switch {
	case workerRef == "":
		return exitcode.Newf(exitcode.Usage, "worker reference is empty")
	case o.from == "" || o.to == "":
		return exitcode.Newf(exitcode.Usage, "--from and --to are required")
	case !hostSetupHostIDRe.MatchString(o.from) || !hostSetupHostIDRe.MatchString(o.to):
		return exitcode.Newf(exitcode.Usage, "--from and --to are %s; the values given are not shown", hostIDRule)
	case o.from == o.to:
		return exitcode.Newf(exitcode.Usage, "--from and --to name the same host")
	}
	for flag, v := range map[string]string{"--workdir": o.workdir, "--from-workdir": o.fromWorkdir} {
		if v != "" && !hostSetupToken(v) {
			return exitcode.Newf(exitcode.Usage, "%s is %s; the value given is not shown", flag, hostSetupTokenRule)
		}
	}
	for flag, v := range map[string]time.Duration{"--idle-timeout": o.idleTimeout, "--timeout": o.opTimeout, "--bind-timeout": o.bindTimeout, "--report-timeout": o.reportTimeout, "--report-for": o.reportFor} {
		if v <= 0 {
			return exitcode.Newf(exitcode.Usage, "%s must be a positive duration", flag)
		}
	}
	// `--workdir="$VAR"` with VAR unset must not mean "the default".
	for _, flag := range []string{"config", "workdir", "from-workdir", "repo", "branch", "base-branch", "receipt-out"} {
		if v, err := cmd.Flags().GetString(flag); err == nil && cmd.Flags().Changed(flag) && strings.TrimSpace(v) == "" {
			return exitcode.Newf(exitcode.Usage, "--%s was given empty (an unset variable?); leave it out for the default", flag)
		}
	}
	var receipt *hostmove.Receipt
	if cmd.Flags().Changed("receipt") {
		r, err := readMoveReceipt(o.receipt)
		if err != nil {
			return err
		}
		receipt = &r
	}
	// joined: the source half on a host that has no host.yaml; platformTo:
	// the target half on one (hadron-cli#3903).
	joined := receipt == nil && strings.TrimSpace(o.config) == ""
	platformTo := receipt != nil && strings.TrimSpace(o.config) == ""
	switch {
	case !joined && cmd.Flags().Changed("report-for"):
		return exitcode.Newf(exitcode.Usage, "--report-for is for the source run without --config, the only one that keeps reporting")
	case joined && o.fromWorkdir != "":
		return exitcode.Newf(exitcode.Usage, "--from-workdir does not apply to a source run without --config: its assignment stays, and names the worktree")
	}
	if hostMovePlatform != "linux" {
		return exitcode.Newf(exitcode.Usage, "team host move needs Linux: it proves with a process census that no agent runs in a worktree")
	}
	var cfg *hostpoller.Config
	var err error
	if !joined && !platformTo {
		if cfg, err = hostpoller.LoadConfig(o.config); err != nil {
			return exitcode.Newf(exitcode.Usage, "--config did not load: %v", err)
		}
	}
	scope, client, err := hostSetupScope(cmd, f)
	if err != nil {
		return err
	}
	ctx := api.WithoutSession(cmd.Context())
	row, err := resolveWorker(ctx, client, scope.Ref, workerRef)
	if err != nil {
		return err
	}
	m := &hostMover{f: f, o: o, cfg: cfg, client: client, appRef: scope.Ref, row: row}
	switch {
	case joined:
		if m.hostClient, m.server, err = joinedHostClient(f, row.AppId, o.from, "--from"); err != nil {
			return err
		}
	case platformTo:
		// The credential is what says this machine is --to; nothing is sent with it.
		if _, m.server, err = joinedHostClient(f, row.AppId, o.to, "--to"); err != nil {
			return err
		}
		m.platformTo = true
	default:
		ref, worker, ok := configWorker(cfg, row)
		if !ok {
			return exitcode.Newf(exitcode.NotFound, "--config lists no entry for this worker (by id, URN or name), so this host cannot run it")
		}
		m.ref, m.worker = ref, worker
	}
	move := hostmove.Move{AppID: row.AppId, WorkerID: row.Id, From: o.from, To: o.to}
	half := "create its worktree there, assign it, hold it leave-alone here and stop its agent on this host"
	if receipt != nil {
		half = "launch its agent on this host"
		if receipt.SourceAssigned {
			half = "remove its assignment to the source host and launch its agent on this host"
		}
	}
	m.confirm = func(context.Context) error {
		return cmdutil.Confirm(f.IOStreams, o.yes, fmt.Sprintf("Move %s from %s to %s: %s?", output.SafeLine(row.DisplayName, 64), o.from, o.to, half))
	}
	// Nobody to ask: refuse now rather than after the checks and their waits.
	if !o.yes && !f.IOStreams.IsInputTerminal() {
		return m.confirm(ctx)
	}
	dto := hostMoveDTO{WorkerID: row.Id, From: o.from, To: o.to}
	if receipt == nil {
		deps := m.sourceDeps()
		// Every source run holds the worker, so Ctrl-C must say what it left.
		var stop func()
		ctx, deps.Confirm, stop = interruptible(ctx, deps.Confirm)
		defer stop()
		r, err := hostmove.Source(ctx, move, deps)
		if err != nil {
			if m.held {
				return m.endedEarly(ctx, moveError(err))
			}
			if !joined && ctx.Err() != nil {
				return exitcode.New(exitcode.Cancelled, err)
			}
			return moveError(err)
		}
		dto.Phase, dto.SessionID, dto.Receipt = "source", r.SessionID, &r
		data, err := json.Marshal(r)
		if err != nil {
			return exitcode.Newf(exitcode.Error, "encoding the receipt: %v", err)
		}
		if o.receiptOut != "" {
			if err := os.WriteFile(o.receiptOut, append(data, '\n'), 0o600); err != nil {
				// The move is done this far: the receipt must still reach the person.
				_, _ = fmt.Fprintf(f.IOStreams.ErrOut, "note: the receipt was not written to --receipt-out (%v); it is in the output below\n", err)
			}
		}
		if err := output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
			now := "This host stays assigned and its health sweep must keep running until the target run has taken over. Now"
			if joined {
				now = "While this command keeps running"
			}
			_, err := fmt.Fprintf(w, "✓ the source agent is stopped. %s, on host %s:\n  amalit team host move %s --from %s --to %s%s --config host.yaml --receipt '%s'\n(host.yaml: the config that host's team host run uses; leave --config out on a host that runs without one)\n",
				now, o.to, row.Id, o.from, o.to, m.scopeFlags(), data)
			return err
		}); err != nil {
			if m.held {
				return m.endedEarly(ctx, moveError(err))
			}
			return err
		}
		if joined {
			if err := m.reportUntilTaken(ctx); err != nil {
				return m.endedEarly(ctx, moveError(err))
			}
		}
		return nil
	}
	res, err := hostmove.Target(ctx, move, *receipt, m.targetDeps())
	dto.Phase, dto.SessionID, dto.Worktree, dto.Launched = "target", res.SessionID, &res.Dir, res.Launched
	if err != nil {
		// The agent runs even though it never bound: a --json caller keeps the record.
		if res.Launched && f.JSON {
			if werr := output.Write(f.IOStreams, f.JSON, dto, nil); werr != nil {
				return werr
			}
		}
		return moveError(err)
	}
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		verb := "launched and resumed"
		if !res.Launched {
			verb = "already resumed"
		}
		_, err := fmt.Fprintf(w, "✓ %s session %s in %s on host %s\n", verb, res.SessionID, res.Dir, o.to)
		return err
	})
}

// moveError gives hostmove's refusals their exit codes; anything else already
// carries one, or is a failed step.
func moveError(err error) error {
	var refusal *hostmove.Error
	if !errors.As(err, &refusal) {
		var coded *exitcode.CodedError
		if errors.As(err, &coded) {
			return err
		}
		return exitcode.New(exitcode.Error, err)
	}
	code := exitcode.Conflict
	switch refusal.Kind {
	case hostmove.Usage:
		code = exitcode.Usage
	case hostmove.NotHere:
		code = exitcode.NotFound
	}
	return exitcode.New(code, err)
}

func readMoveReceipt(v string) (hostmove.Receipt, error) {
	var r hostmove.Receipt
	data := []byte(strings.TrimSpace(v))
	if len(data) == 0 {
		return r, exitcode.Newf(exitcode.Usage, "--receipt is empty")
	}
	if data[0] != '{' {
		raw, err := os.ReadFile(v) // #nosec G304 — the path the caller named
		if err != nil {
			return r, exitcode.Newf(exitcode.Usage, "reading --receipt: %v", err)
		}
		data = raw
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, exitcode.Newf(exitcode.Usage, "--receipt is not a move receipt: %v", err)
	}
	return r, nil
}

// configWorker is the host.yaml entry that names this worker.
func configWorker(cfg *hostpoller.Config, row gen.WorkerFields) (string, hostpoller.WorkerConfig, bool) {
	for ref, w := range cfg.Workers {
		if ref == row.Id || strings.EqualFold(ref, row.DisplayName) || (row.Urn != nil && strings.EqualFold(ref, *row.Urn)) {
			return ref, w, true
		}
	}
	return "", hostpoller.WorkerConfig{}, false
}

// callerRunsIn reports whether this process or any ancestor of it works in dir:
// a move run by the agent it is about to stop would end half way.
func callerRunsIn(dir string) (bool, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false, err
	}
	for pid := os.Getpid(); pid > 1; {
		cwd, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
		if err == nil && (cwd == root || strings.HasPrefix(cwd, root+string(filepath.Separator))) {
			return true, nil
		}
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)) // #nosec G304
		if err != nil {
			return false, err
		}
		fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		if len(fields) < 2 {
			return false, fmt.Errorf("unreadable /proc/%d/stat", pid)
		}
		if _, err := fmt.Sscan(fields[1], &pid); err != nil {
			return false, err
		}
	}
	return false, nil
}

type hostMover struct {
	// agentTabs are the terminals the source agent was proven idle in.
	agentTabs []string

	f      *cmdutil.Factory
	o      hostMoveOptions
	cfg    *hostpoller.Config
	client graphql.Client
	appRef string
	row    gen.WorkerFields
	ref    string
	worker hostpoller.WorkerConfig
	// hostClient speaks with the joined source host's own key; nil otherwise.
	hostClient graphql.Client
	// server is where the joined source's credential was issued.
	server string
	// sessionID is the moved session, known to a joined source once held.
	sessionID string
	// markAt is when the server says the mark this run set was written: what
	// its own clear names. Empty where the set's answer was lost.
	markAt string
	// held: this run holds the worker and has not released it.
	held bool
	// platformTo: a target run on a host that takes its workers from the
	// platform (hadron-cli#3903); cfg is then built from its assignment and
	// Orca's lists once the assignment is read, and facts kept for its account.
	platformTo bool
	facts      *hostfacts.Facts
	// awaitTarget: the target neither has nor registers the worker, so the
	// source run assigns it and then waits for the target to register it
	// before it creates the worktree there (hadron-cli#3903).
	awaitTarget bool
	// targetBefore is --to's own assignment, nil where it did not have the
	// worker before this run wrote.
	targetBefore *moveAssignment

	// Read by the source preflight and used by the writes after it.
	assignment    *moveAssignment
	targetHasTree bool
	// sourceWorkdir is the source assignment's worktree, read before the move.
	sourceWorkdir string
	launch        hostpoller.OrcaLaunchSpec
	confirm       func(context.Context) error
}

type moveAssignment struct {
	workdir, family        string
	model, effort, account *string
}

func (m *hostMover) assignments(ctx context.Context, host string) (string, *moveAssignment, error) {
	r, err := gen.TeamHostSetupWithProfile(ctx, m.client, m.appRef, &host)
	if err != nil {
		return "", nil, api.MapError(err)
	}
	if r == nil || r.HostSetup == nil {
		return "", nil, exitcode.Newf(exitcode.Error, "the server answered without a host setup")
	}
	for _, a := range r.HostSetup.Assignments {
		if a != nil && a.HostId == host && a.WorkerId == m.row.Id {
			return string(r.HostSetup.Source), &moveAssignment{workdir: a.Workdir, family: a.Family, model: a.Model, effort: a.Effort, account: a.AccountProfile}, nil
		}
	}
	return string(r.HostSetup.Source), nil, nil
}

func (m *hostMover) session(ctx context.Context, id string) (hostmove.Session, error) {
	s, err := gen.GetTeamSession(ctx, m.client, id)
	if err != nil {
		return hostmove.Session{}, api.MapError(err)
	}
	if s == nil || s.Session == nil {
		return hostmove.Session{}, exitcode.Newf(exitcode.NotFound, "the worker session was not found, or is not visible to you")
	}
	live, err := gen.GetBoundSessionLiveness(ctx, m.client, id)
	if err != nil {
		return hostmove.Session{}, api.MapError(err)
	}
	if live == nil || live.Session == nil {
		return hostmove.Session{}, exitcode.Newf(exitcode.NotFound, "the worker session was not found, or is not visible to you")
	}
	out := hostmove.Session{Ended: s.Session.EndedAt != nil, Live: live.Session.IsLive}
	if s.Session.WorkerId != nil {
		out.WorkerID = *s.Session.WorkerId
	}
	return out, nil
}

// sourceToken is the worktree's name on the source host.
func (m *hostMover) sourceToken() string {
	if m.o.fromWorkdir == "" {
		return m.sourceWorkdir
	}
	return m.o.fromWorkdir
}

func (m *hostMover) sourceTree() (string, error) {
	token := m.sourceToken()
	if token == "" {
		if m.hostClient != nil {
			return "", exitcode.Newf(exitcode.NotFound, "the worker has no assignment on the source host, so there is nothing to move off it; if an earlier run removed it and stopped nothing, first confirm the source agent is stopped, and only then clear the leave-alone mark with `amalit team worker leave-alone %s --off%s`; if you cannot tell whether it still runs, leave the mark in place", m.row.Id, m.scopeFlags())
		}
		return "", m.sourceUnassigned(exitcode.NotFound)
	}
	if m.hostClient != nil {
		return "", nil // Orca names the tree: joinedTree
	}
	return m.cfg.WorktreePath(token), nil
}

func (m *hostMover) sourceDeps() hostmove.SourceDeps {
	return hostmove.SourceDeps{
		Binding: func(ctx context.Context) (hostmove.Binding, error) {
			_, a, err := m.assignments(ctx, m.o.from)
			if err != nil {
				return hostmove.Binding{}, err
			}
			m.assignment = a
			if a != nil {
				m.sourceWorkdir = a.workdir
			}
			dir, err := m.sourceTree()
			if err != nil {
				return hostmove.Binding{}, err
			}
			if m.hostClient != nil {
				if dir, err = m.joinedTree(ctx); err != nil {
					return hostmove.Binding{}, err
				}
			}
			b := delivery.WorktreeBindingIdentity(dir)
			if err := untrustedMoveBinding("source", dir, b); err != nil {
				return hostmove.Binding{}, err
			}
			return hostmove.Binding{Dir: dir, WorkerID: b.WorkerID, SessionID: b.SessionID}, nil
		},
		Session:        m.session,
		CallerInside:   func(_ context.Context, dir string) (bool, error) { return hostMoveCallerInside(dir) },
		Preflight:      m.preflight,
		Confirm:        m.confirm,
		CreateWorktree: m.createWorktree,
		Hold:           m.hold,
		Placed:         m.placed,
		UnassignTarget: m.unassignTarget,
		TargetWasAssigned: func() bool {
			return m.targetBefore != nil
		},
		Assign: func(ctx context.Context) error {
			a, replace := m.assignment, true
			// A target that already had the worker keeps its own settings, so
			// the source's are never written over them: nothing would put them
			// back if this run gave up (hadron-cli#3828). Only a --workdir
			// that moves it is written, with the target's own profile, since a
			// replace clears whatever it is not sent.
			if own := m.targetBefore; own != nil {
				// The preflight's read is minutes old by now, and the source
				// goes only if the target still holds what was read then.
				_, now, err := m.assignments(ctx, m.o.to)
				if err != nil {
					return err
				}
				if now == nil {
					return m.targetRemoved(ctx, own)
				}
				if !reflect.DeepEqual(now, own) {
					return exitcode.Newf(exitcode.Conflict, "the target's assignment was changed while this run was under way, so nothing was stopped: run this again, which reads it afresh")
				}
				if m.o.workdir == own.workdir {
					return nil
				}
				a = own
			}
			_, err := gen.TeamHostAssignWithProfile(ctx, m.client, &gen.AssignHostWorkerInput{AppRef: m.appRef, HostId: m.o.to, Worker: m.row.Id,
				Workdir: m.o.workdir, Family: a.family, Model: a.model, Effort: a.effort, AccountProfile: a.account, Replace: &replace})
			if err != nil {
				return api.MapErrorKeepingCode(err)
			}
			return nil
		},
		SourceStillRuns: func(ctx context.Context) (bool, error) {
			r, err := gen.HostDesiredState(ctx, m.client, m.appRef, m.o.from)
			if err != nil {
				return false, api.MapError(err)
			}
			if r == nil || r.HostDesiredState == nil || r.HostDesiredState.HostId != m.o.from {
				return false, exitcode.Newf(exitcode.Error, "the server answered without the source host's desired state")
			}
			for _, w := range r.HostDesiredState.Workers {
				if w != nil && w.WorkerId == m.row.Id && w.Desired != nil && string(*w.Desired) == "RUNNING" {
					return true, nil
				}
			}
			return false, nil
		},
		WaitIdle: m.waitIdle,
		Stop:     hostMoveStop,
		Census:   moveCensus,

		ClearStopped: m.clearStopped,
		Now:          func() string { return time.Now().UTC().Format(time.RFC3339) },
	}
}

// targetRemoved says what a source run does once the target's assignment, own,
// is gone. An earlier run may have removed the source's and left its agent
// running, and then the hold has to stay.
func (m *hostMover) targetRemoved(ctx context.Context, own *moveAssignment) error {
	_, source, err := m.assignments(ctx, m.o.from)
	if err == nil && source != nil {
		return exitcode.Newf(exitcode.Conflict, "%w, so nothing was stopped: run this again, which assigns it with the source's settings", hostmove.ErrTargetRemoved)
	}
	return exitcode.Newf(exitcode.Conflict, "%w, so nothing was stopped and the worker stays marked leave-alone, as an agent may still run on the source: assign it to host %s again with `amalit team host assign %s --host %s --workdir %s --family %s%s` (add its model, effort and account profile)",
		hostmove.ErrNoAssignmentLeft, m.o.to, m.row.Id, m.o.to, cmdutil.ShellQuote(output.SafeCell(own.workdir)), cmdutil.ShellQuote(output.SafeCell(own.family)), m.scopeFlags())
}

func (m *hostMover) terminalReport(ctx context.Context) (*hostmove.Report, error) {
	r, err := gen.GetWorkerTerminal(ctx, m.client, m.row.Id)
	if err != nil {
		return nil, api.MapError(err)
	}
	if r == nil || r.Worker == nil || r.Worker.Terminal == nil {
		return nil, nil
	}
	t := r.Worker.Terminal
	out := &hostmove.Report{Status: string(t.Status), CheckedAt: t.CheckedAt, ReportedAt: t.ReportedAt}
	if t.Host != nil {
		out.Host = t.Host.Id
	}
	if t.Reason != nil {
		out.Reason = string(*t.Reason)
	}
	return out, nil
}

// reportClock starts --report-timeout at the first wait, not at the command's start.
func (m *hostMover) reportClock() func() time.Time {
	var at time.Time
	return func() time.Time {
		if at.IsZero() {
			at = time.Now().Add(m.o.reportTimeout)
		}
		return at
	}
}

func (m *hostMover) waitReport(ctx context.Context, deadline time.Time) error {
	if !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(hostMovePoll):
		return nil
	}
}

// sourceRunsFromConfig refuses a source host that may run from the platform. Such a host's registration
// poller sends no report for an idle worker, so the target would wait for one in vain: there the source run
// itself reports (hadron-cli#3790), which it does only without --config. Both local facts are needed: the --config poller saved --from as its own host id, and
// no poller here runs without --config (a host moved to the platform keeps its old state file).
func (m *hostMover) sourceRunsFromConfig() error {
	const why = "a host that takes its workers from the platform does not report an idle worker by itself: move off it by running this without --config; nothing was changed"
	state, err := hostpoller.LoadState(m.cfg.StateFile)
	if err != nil {
		return exitcode.Newf(exitcode.Error, "the --config poller's state file did not load: %v", err)
	}
	if got := state.RegisteredHostID(); got != m.o.from {
		return exitcode.Newf(exitcode.Conflict, "the --config poller has not registered as --from (its state file names another host or none): pass the host.yaml this host's `team host run` uses. %s", why)
	}
	pids, err := hostMovePlatformPollers()
	if err != nil {
		return exitcode.Newf(exitcode.Error, "%v, so a `team host run` with no --config cannot be ruled out: %s", err, why)
	}
	if len(pids) > 0 {
		return exitcode.Newf(exitcode.Conflict, "a `team host run` with no --config is running here (pid %d): %s", pids[0], why)
	}
	return nil
}

// preflight reads what the writes need and refuses a move that could not
// finish, before the first of them.
func (m *hostMover) preflight(ctx context.Context) error {
	joined := m.hostClient != nil
	if !joined {
		if err := m.sourceRunsFromConfig(); err != nil {
			return err
		}
	}
	source, onSource, err := m.assignments(ctx, m.o.from)
	if err != nil {
		return err
	}
	if source != string(gen.HostSetupSourceServer) {
		return exitcode.Newf(exitcode.Conflict, "the App's staffing source is not SERVER, so removing the source assignment would not stop the source host running the worker; nothing was changed")
	}
	// Before "assigned to neither host" below, which does not say who has it.
	if err := m.checkConflictingMove(ctx); err != nil {
		return err
	}
	_, there, err := m.assignments(ctx, m.o.to)
	if err != nil {
		return err
	}
	m.targetBefore = there
	if onSource == nil && there != nil {
		return m.sourceUnassigned(exitcode.Conflict)
	}
	if m.assignment == nil {
		return exitcode.Newf(exitcode.NotFound, "the worker is assigned to neither host, so there is no assignment to move")
	}
	if m.o.workdir == "" {
		m.o.workdir = m.assignment.workdir
		if there != nil {
			m.o.workdir = there.workdir
		}
	}
	hosts, _, err := readAllHosts(ctx, m.client, m.appRef)
	if err != nil {
		return err
	}
	if joined {
		if err := m.sourceCanReport(ctx, hosts); err != nil {
			return err
		}
	}
	for _, h := range hosts {
		if h.HostID != m.o.to {
			continue
		}
		if !h.Live {
			return exitcode.Newf(exitcode.Conflict, "the target host has not checked in lately, so nothing was changed: start its poller")
		}
		listed, trees := false, []string{}
		for _, w := range h.Workers {
			if w.WorkerID == m.row.Id {
				listed, trees = true, w.Worktrees
			}
		}
		// Under a server-held setup a host registers only the workers it is
		// assigned, from its next check-in on (hadron-server#4222).
		if !listed && there != nil {
			return exitcode.Newf(exitcode.Conflict, "the worker is placed on the target host, but the host has not registered it since, so nothing was changed: run this again after the target's next check-in (it checks in every %d s; `amalit team host list` shows the worker there once it has). A target that runs from a host.yaml must also list the worker there", h.PollIntervalSeconds)
		}
		// Neither assigned nor registered there: the run assigns it, under the
		// hold, and waits for the target to take it up (Placed).
		m.awaitTarget = !listed
		m.targetHasTree = slices.Contains(trees, m.o.workdir)
		if !m.targetHasTree && strings.TrimSpace(m.o.repo) == "" {
			return m.missingTree()
		}
		// A worktree the move will create needs a branch: refuse now, before
		// the first write, rather than at the creation step after the target
		// has been assigned (cli#4592).
		if !m.targetHasTree {
			if _, err := m.worktreeBranch(path.Base(m.o.workdir)); err != nil {
				return err
			}
		}
		if !joined {
			return m.sourceReports(ctx)
		}
		return nil
	}
	return exitcode.Newf(exitcode.NotFound, "the target host is not registered with the App (see `amalit team host list`)")
}

// missingTree refuses a run without --repo whose target worktree is missing, or
// is not known to be there: only a host that has the worker registers its
// worktrees, and finding out would take the writes (hadron-cli#3946).
func (m *hostMover) missingTree() error {
	tree := cmdutil.ShellQuote(output.SafeCell(m.o.workdir))
	if m.awaitTarget {
		return exitcode.Newf(exitcode.Usage, "the target host %s does not have the worker yet, so it is not known whether the worktree %s is there; nothing was changed. Run this again with --repo <owner/name> (and --branch if the default is wrong): the worktree is created if it is missing, and used as it is if it is there", m.o.to, tree)
	}
	return exitcode.Newf(exitcode.Usage, "the target host %s does not register the worktree %s: it is missing there, could not be checked there, or is not listed for the worker (`amalit team host status` on that host tells which, if it runs from a host.yaml); nothing was changed. Run this again with --repo <owner/name> (and --branch if the default is wrong) to have it created, or put it there yourself and run this again after that host's next check-in", m.o.to, tree)
}

// sourceReports waits for a new report from the source host: without one the
// target could never show the agent is gone, and would refuse after it was
// stopped. The source stays assigned, so it goes on reporting after the writes.
func (m *hostMover) sourceReports(ctx context.Context) error {
	deadline := m.reportClock()
	_, _ = fmt.Fprintf(m.f.IOStreams.ErrOut, "waiting for a terminal report from host %s\n", m.o.from)
	_, err := hostmove.NextReport(ctx, m.o.from, m.terminalReport,
		func(ctx context.Context) error { return m.waitReport(ctx, deadline()) },
		func(hostmove.Report) bool { return true })
	return err
}

// sourceUnassigned refuses a source that does not have the worker. An older release's
// source run removed the source's assignment before it stopped the agent, and a
// host without the assignment reports the worker no more (hadron-cli#3903).
func (m *hostMover) sourceUnassigned(code int) error {
	tree := "<its-worktree-there>"
	if m.o.fromWorkdir != "" {
		tree = m.o.fromWorkdir
	}
	return exitcode.Newf(code, "the worker has no assignment on the source host, which can then not report whether its agent still runs; nothing was changed. If the worker already runs on host %s there is nothing to do. If a source run of an older release stopped half way, leave the leave-alone mark in place, assign the worker to the source again with `amalit team host assign %s --host %s --workdir %s --family '<the-family-it-had-there>'%s` (with its model, effort and account profile), and run this again after that host's next check-in",
		m.o.to, m.row.Id, m.o.from, cmdutil.ShellQuote(output.SafeCell(tree)), m.scopeFlags())
}

func (m *hostMover) createWorktree(ctx context.Context) error {
	// A target that does not have the worker yet creates nothing for it:
	// placed asks once the assignment has reached it.
	if m.targetHasTree || m.awaitTarget {
		return nil
	}
	return m.issueWorktree(ctx)
}

// placed waits, after the assignment, until the target registers the worker,
// and then creates the worktree there if it lacks it (hadron-cli#3903). A
// target that does not register it within --timeout fails the step, and the
// run takes its assignment off again.
func (m *hostMover) placed(ctx context.Context) error {
	if !m.awaitTarget {
		return nil
	}
	_, _ = fmt.Fprintf(m.f.IOStreams.ErrOut, "waiting for host %s to register the worker at its next check-in\n", m.o.to)
	wait, cancel := context.WithTimeout(ctx, m.o.opTimeout)
	defer cancel()
	interval := 0
	for {
		hosts, _, err := readAllHosts(wait, m.client, m.appRef)
		if err != nil && wait.Err() == nil {
			return err
		}
		for _, h := range hosts {
			if h.HostID != m.o.to {
				continue
			}
			interval = h.PollIntervalSeconds
			for _, w := range h.Workers {
				if w.WorkerID != m.row.Id {
					continue
				}
				m.targetHasTree = slices.Contains(w.Worktrees, m.o.workdir)
				if m.targetHasTree {
					return nil
				}
				return m.issueWorktree(ctx)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait.Done():
			return exitcode.Newf(exitcode.Conflict, "the target host did not register the worker within %s of its assignment (%s), so nothing was stopped: check that its `team host run` is running; one that runs from a host.yaml must list the worker there. Run this again, with a longer --timeout if the host checks in less often", m.o.opTimeout, checksIn(interval))
		case <-time.After(hostMovePoll):
		}
	}
}

// checksIn says how often a host checks in, from its registration's interval.
func checksIn(seconds int) string {
	if seconds <= 0 {
		return "its check-in interval was not read"
	}
	return fmt.Sprintf("it checks in every %d s", seconds)
}

// worktreeBranch is the branch a created worktree gets: --branch, else the
// default built from the worker's name. A nameless worker's displayName is its
// URN, which is no git ref, so there is no default for it: the move refuses
// asking for --branch (cli#4584) — and preflight asks the same question before
// the first write, so it never fails mid-move (cli#4592).
func (m *hostMover) worktreeBranch(label string) (string, error) {
	if branch := strings.TrimSpace(m.o.branch); branch != "" {
		return branch, nil
	}
	branch, ok := defaultWorktreeBranch(m.row.DisplayName, label)
	if !ok {
		return "", exitcode.Newf(exitcode.Usage, "no default branch can be built from the worker name %q (a nameless worker shows as its URN, and a name with spaces is no git branch either); give the branch with --branch <name>; nothing was changed", m.row.DisplayName)
	}
	return branch, nil
}

// issueWorktree has the target host create the worktree, and waits for it.
func (m *hostMover) issueWorktree(ctx context.Context) error {
	repo, label := strings.TrimSpace(m.o.repo), path.Base(m.o.workdir)
	// The host names the new tree from the repo and the label; a --workdir it
	// could not produce would be assigned and never exist.
	if m.o.workdir != path.Base(repo)+"/"+label && m.o.workdir != repo+"/"+label {
		return exitcode.Newf(exitcode.Usage, "--workdir must be <repo name>/<name> for the repo given by --repo")
	}
	branch, err := m.worktreeBranch(label)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(map[string]string{"repo": repo, "baseBranch": m.o.baseBranch, "branchName": branch, "label": label})
	if err != nil {
		return err
	}
	args := json.RawMessage(raw)
	// The wait for an idle agent can take minutes.
	if err := m.checkConflictingMove(ctx); err != nil {
		return err
	}
	resp, err := gen.IssueHostOperation(ctx, m.client, &gen.IssueHostOperationInput{AppRef: m.appRef, HostId: m.o.to, Worker: m.row.Id, Type: "worktree.create", Args: &args})
	if err != nil {
		return api.MapErrorKeepingCode(err)
	}
	if resp == nil || resp.IssueHostOperation == nil {
		return exitcode.Newf(exitcode.Error, "server returned no host operation")
	}
	return m.awaitOperation(ctx, resp.IssueHostOperation.Id)
}

func (m *hostMover) awaitOperation(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, m.o.opTimeout)
	defer cancel()
	late := func() error {
		return exitcode.Newf(exitcode.Conflict, "the target host has not finished creating the worktree (operation %s); nothing else was changed, run this again", id)
	}
	host, worker := m.o.to, m.row.Id
	for {
		page, err := readHostOperations(ctx, m.client, m.appRef, &host, nil, &worker, nil, nil)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return late() // the time ran out during the read
			}
			return err
		}
		for _, op := range page.Items {
			if op.ID != id {
				continue
			}
			switch gen.HostOperationStatus(op.Status) {
			case gen.HostOperationStatusSucceeded:
				return nil
			case gen.HostOperationStatusFailed:
				return exitcode.Newf(exitcode.Error, "the target host could not create the worktree (operation %s); see `amalit team host ops --worker %s`", id, m.row.Id)
			}
		}
		select {
		case <-ctx.Done():
			return late()
		case <-time.After(hostMovePoll):
		}
	}
}

// waitIdle returns once every agent terminal in dir shows an idle agent with an
// empty composer, and every agent process there runs in one of those terminals,
// on two reads in a row. Anything else can not be proven idle, and is never
// stopped.
func (m *hostMover) waitIdle(ctx context.Context, dir string) error {
	n, err := moveCensus(ctx, dir)
	if err != nil || n == 0 {
		return err // nothing runs there: an earlier run already stopped it
	}
	orca := orcaterm.NewClient(orcaRunner(m.orcaBin()))
	ctx, cancel := context.WithTimeout(ctx, m.o.idleTimeout)
	defer cancel()
	quiet := 0
	for {
		handles, err := agentsIdle(ctx, orca, dir)
		if err != nil {
			return err
		}
		owners, err := censusAgain(ctx, dir, hostMoveOwners)
		if err != nil && ctx.Err() == nil {
			return err
		}
		// An error left here is the wait having ended, which is said below.
		idle := err == nil && len(handles) > 0
		for _, a := range owners {
			idle = idle && slices.Contains(handles, a.Handle)
		}
		if quiet++; !idle {
			quiet = 0
		}
		if quiet >= 2 {
			m.agentTabs = handles
			return nil
		}
		select {
		case <-ctx.Done():
			state := "nothing was changed, run this again when it is idle"
			if m.sessionID != "" {
				state = "run this again when it is idle"
			}
			return exitcode.Newf(exitcode.Conflict, "the source agent was not proven idle within %s (a busy or unreadable terminal, a draft, or an agent process outside the worktree's Orca terminals), so it was not stopped; %s", m.o.idleTimeout, state)
		case <-time.After(hostMovePoll):
		}
	}
}

// agentsIdle names the agent terminals of dir when every one of them is idle
// with an empty composer, and none when any is not.
func agentsIdle(ctx context.Context, orca *orcaterm.Client, dir string) ([]string, error) {
	terms, err := orca.List(ctx)
	if err != nil {
		return nil, exitcode.Newf(exitcode.Conflict, "Orca's terminals could not be listed, so the source agent can not be proven idle: %v", err)
	}
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	handles := []string{}
	for _, t := range terms {
		got, err := filepath.EvalSymlinks(t.WorktreePath)
		if err != nil || got != want {
			continue
		}
		sc := orca.ReadScreen(ctx, t.Handle)
		family := orcaterm.ScreenAgentFamily(sc)
		if family == "" {
			family = t.Identity()
		}
		if family == "" {
			continue // a shell
		}
		handles = append(handles, t.Handle)
		if state, _ := orcaterm.ReadComposer(sc, family); state != orcaterm.ComposerEmpty {
			return nil, nil
		}
		if live, _ := orcaterm.IdleProofAt(sc, family, time.Now()); live != orcaterm.Idle {
			return nil, nil
		}
	}
	return handles, nil
}

func (m *hostMover) orcaBin() string {
	return cmp.Or(m.cfg.OrcaLaunch.OrcaBin, m.cfg.Delivery.OrcaBin, "orca")
}

// clearReads is how many times clearStopped looks before it gives up, and
// clearSettled how many it lets a tab settle before closing it: a shell takes a
// moment to draw its prompt, and Orca to drop the agent it named.
const (
	clearReads   = 10
	clearSettled = 3
)

// clearStopped closes the terminals in which the stopped agent's screen is
// still up, with no agent in dir. Such a screen reads locked to the host's
// health sweep, and the target run refuses a source that reports that
// (hadron-cli#3903). A tab that went with its agent, or that shows a shell
// prompt, needs nothing. One in which anything but its own shell may run is
// never closed.
func (m *hostMover) clearStopped(ctx context.Context, dir string) error {
	orca := orcaterm.NewSweepClient(orcaRunner(m.orcaBin()))
	why := ""
	for read := 1; ; read++ {
		left, others, err := m.stoppedScreens(ctx, orca, dir)
		if err != nil {
			return err
		}
		if len(left) == 0 {
			for _, h := range others {
				_, _ = fmt.Fprintf(m.f.IOStreams.ErrOut, "note: terminal %s in the source worktree shows neither a shell prompt nor an agent, so it was left; if the target run says an agent runs on the source host, close it\n", output.SafeCell(h))
			}
			return nil
		}
		if read > clearReads {
			return exitcode.Newf(exitcode.Conflict, "the stopped agent's screen is still up in terminal %s and something may still run there, so it was not closed and no receipt was written: the source host would report it as a locked agent%s. End what runs there", output.SafeCell(left[0].Handle), why)
		}
		if read >= clearSettled {
			for _, t := range left {
				err := closeStopped(ctx, orca, dir, t)
				if errors.Is(err, errAgentReturned) {
					return exitcode.New(exitcode.Conflict, err)
				}
				// After a refused census the next look takes another.
				if why = ""; err != nil {
					why = " (" + output.SafeLine(err.Error(), 300) + ")"
				}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(hostMovePoll):
		}
	}
}

var errAgentReturned = errors.New("an agent runs in the source worktree again, so the target must not resume")

// closeStopped closes t if only its own shell runs there; otherwise the caller
// looks again. A failed close shows as the terminal still being there.
func closeStopped(ctx context.Context, orca *orcaterm.Client, dir string, t orcaterm.Terminal) error {
	if t.Identity() != "" {
		return nil
	}
	if atShell, err := hostMoveAtShell(t.Handle); err != nil || !atShell {
		return err
	}
	// Last, so an agent started since the stop is seen. One census: the caller
	// takes a refused one again by looking again.
	n, err := hostMoveCensus(ctx, dir)
	if err != nil {
		return err
	}
	if n != 0 {
		return errAgentReturned
	}
	_ = orca.CloseTerminal(ctx, t.Handle)
	return nil
}

// stoppedScreens are dir's terminals that would not be reported as without an
// agent: those the stopped agent ran in, that show one or that Orca names one in,
// and the others.
func (m *hostMover) stoppedScreens(ctx context.Context, orca *orcaterm.Client, dir string) (left []orcaterm.Terminal, others []string, err error) {
	terms, err := orca.List(ctx)
	if err != nil {
		return nil, nil, exitcode.Newf(exitcode.Conflict, "Orca's terminals could not be listed, so it is not known whether the stopped agent's screen is still up: %v", err)
	}
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, t := range terms {
		got, err := filepath.EvalSymlinks(t.WorktreePath)
		if err != nil || got != want {
			continue
		}
		sc := orca.ReadScreen(ctx, t.Handle)
		if orcaterm.Classify(t, sc, time.Now()).Status == terminalstatus.Dark {
			continue
		}
		if slices.Contains(m.agentTabs, t.Handle) || t.Identity() != "" || orcaterm.ScreenAgentFamily(sc) != "" {
			left = append(left, t)
		} else {
			others = append(others, t.Handle)
		}
	}
	return left, others, nil
}

func (m *hostMover) targetDeps() hostmove.TargetDeps {
	reportDeadline := m.reportClock()
	d := hostmove.TargetDeps{
		OldReceiptAdvice: func() string {
			scope := m.scopeFlags()
			return fmt.Sprintf(". Make sure no agent of this worker runs on either host, take it off this one with `amalit team host unassign %s --host %s%s`, assign it to the source again with `amalit team host assign %s --host %s --workdir '<its-worktree-there>' --family '<its-family>'%s` (with its model, effort and account profile), and run the source step again with this version", m.row.Id, m.o.to, scope, m.row.Id, m.o.from, scope)
		},
		Here: func(context.Context) error {
			if m.platformTo {
				return nil // its stored host credential said so
			}
			state, err := hostpoller.LoadState(m.cfg.StateFile)
			if err != nil {
				return exitcode.Newf(exitcode.Error, "the --config poller's state file did not load: %v", err)
			}
			if state.RegisteredHostID() != m.o.to {
				return exitcode.Newf(exitcode.NotFound, "the --config poller has not registered as --to (its state file names another host or none): run this on the --to host with the host.yaml its `team host run` uses")
			}
			return nil
		},
		Lock: func(ctx context.Context) (func(), error) {
			dir, err := m.targetTree(ctx)
			if err != nil {
				return nil, err
			}
			release, err := delivery.LockMove(dir)
			if errors.Is(err, delivery.ErrMoveLockBusy) {
				return nil, exitcode.Newf(exitcode.Conflict, "%v: wait for that run to finish", err)
			}
			if err != nil {
				return nil, exitcode.Newf(exitcode.Error, "locking the target worktree: %v", err)
			}
			return release, nil
		},
		Prepare: func(_ context.Context, dir string) error {
			server, err := m.f.Server()
			if err != nil {
				return err
			}
			if m.platformTo {
				m.launch, err = hostpoller.MovedPlatformLaunchSpec(m.cfg, hostMoveAccounts(m.facts), m.row.Id, server, dir)
			} else {
				m.launch, err = hostpoller.MovedLaunchSpec(m.cfg, m.ref, m.row.Id, server, dir)
			}
			if err != nil {
				return exitcode.Newf(exitcode.Usage, "%v", err)
			}
			return nil
		},
		Session: m.session,
		Assigned: func(ctx context.Context, host string) (bool, error) {
			_, a, err := m.assignments(ctx, host)
			if host == m.o.to && a != nil {
				m.assignment = a
			}
			return a != nil, err
		},
		Worktree: func(ctx context.Context) (string, *hostmove.Binding, error) {
			dir, err := m.targetTree(ctx)
			if err != nil {
				return "", nil, err
			}
			if err := (hostpoller.ExecHost{}).CheckDirectory(dir); err != nil {
				if m.platformTo && hostpoller.DirectoryAbsent(err) {
					return "", nil, exitcode.Newf(exitcode.NotFound, "the target worktree Orca lists is not on this machine; run this on the --to host, which holds that host's `team host join` credential")
				}
				const left = "this step changed nothing, and what the source step did stands: the source agent stopped, the worker marked leave-alone"
				tree := cmdutil.ShellQuote(output.SafeCell(m.assignment.workdir))
				if !hostpoller.DirectoryAbsent(err) {
					return "", nil, exitcode.Newf(exitcode.NotFound, "the target worktree %s could not be checked on this machine, and may be there (%s); %s. Make it readable to this user, then run this step again", tree, output.SafeCell(err.Error()), left)
				}
				return "", nil, exitcode.Newf(exitcode.NotFound, "the target worktree %s is not on this machine; %s. If this is not the --to host, run this there with its own --config. If it is, the worktree is missing: after this host's next check-in run the source step again with --repo <owner/name>, which creates it, and then this step with the new receipt", tree, left)
			}
			b := delivery.WorktreeBindingIdentity(dir)
			if err := untrustedMoveBinding("target", dir, b); err != nil {
				return "", nil, err
			}
			if b.WorkerID == "" && b.SessionID == "" {
				return dir, nil, nil
			}
			return dir, &hostmove.Binding{Dir: dir, WorkerID: b.WorkerID, SessionID: b.SessionID}, nil
		},
		Census:  moveCensus,
		Confirm: m.confirm,
		Report:  m.terminalReport,
		Wait:    func(ctx context.Context) error { return m.waitReport(ctx, reportDeadline()) },
		ResumeClaim: func(ctx context.Context, id string) error {
			if _, err := gen.CreateResumeClaim(ctx, m.client, id); err != nil {
				return api.MapError(err)
			}
			return nil
		},
		Launch: func(ctx context.Context, _ string) error {
			if err := hostMoveLaunch(ctx, m.cfg, m.launch); err != nil {
				return exitcode.Newf(exitcode.Error, "launching the agent failed: %v; run this again", err)
			}
			return nil
		},
		AwaitBinding: func(ctx context.Context, dir, sessionID string) error {
			return awaitMoveBinding(ctx, dir, sessionID, m.row.Id, m.o.bindTimeout, hostMovePoll, delivery.WorktreeBindingIdentity)
		},
	}
	m.takeOverDeps(&d)
	return d
}

// targetTree is the target worktree on this machine. On a host that takes its
// workers from the platform it is resolved from the target's assignment, read
// by then, and Orca's lists, as that host's own poll resolves it; once, so
// every read in the run names the same tree.
func (m *hostMover) targetTree(ctx context.Context) (string, error) {
	if !m.platformTo {
		return m.cfg.WorktreePath(m.assignment.workdir), nil
	}
	if m.cfg == nil {
		cfg, facts, err := platformHostConfig(ctx, m.row, m.o.to, m.assignment)
		if err != nil {
			return "", err
		}
		m.cfg, m.facts = cfg, facts
	}
	return platformTree(m.cfg, m.assignment.workdir)
}

// awaitMoveBinding waits for dir's binding to name the worker and the resumed session. A binding that is found and not believed
// (it was trusted, or absent, when the move began and turned loose, foreign or a link while it waited) ends the wait at once with
// the same typed refusal the move gives at its start, naming the reason; the bind timeout message is for a binding that never
// appears or never names the session (cli#4780).
//
// The stop is on NotTrusted being set at all, so it also fires on the two cases that are not a planted file: a binding that is
// not valid JSON, and a .git pointer that cannot be read (both set NotTrusted). That is right while the binding is written
// atomically (cacheHandle.writeAtomic, state.go: a temp file and a rename, so a reader never sees a half-written one), so a non-JSON binding is a damaged one and not one about to be
// completed; a writer that stopped being atomic would end this wait early on a file a moment from being valid (cli#4783).
func awaitMoveBinding(ctx context.Context, dir, sessionID, workerID string, timeout, poll time.Duration, read func(string) delivery.LaunchBindingIdentity) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		b := read(dir)
		if b.NotTrusted != "" {
			// Same refusal type as the start of the move (Conflict); the agent is already launched, so the wording says what the
			// move can no longer confirm rather than that nothing was moved.
			return exitcode.Newf(exitcode.Conflict, "the launched agent's worktree %s has a session binding that is not trusted, so the move cannot confirm session %s resumed: %s; read its terminal", dir, sessionID, b.NotTrusted)
		}
		if b.SessionID == sessionID && b.WorkerID == workerID {
			return nil
		}
		select {
		case <-ctx.Done():
			return exitcode.New(exitcode.Conflict, errors.New(hostMoveBindTimeoutMessage(sessionID, timeout)))
		case <-time.After(poll):
		}
	}
}

// hostMoveBindTimeoutMessage is what the move says when the launched agent did not resume the session in time. Two
// routes, never mixed: a session that is no longer live needs a claim and a plain start; a session that is still live
// needs no claim, only --force, because the source host was its last driver (cli#4475, cli#4504).
func hostMoveBindTimeoutMessage(sessionID string, timeout time.Duration) string {
	return fmt.Sprintf("the agent was launched but has not resumed session %s within %s: read its terminal. "+
		"If the session is no longer live, write a claim (`amalit team session resume-claim --session %s`) and have it run `amalit team session start`. "+
		"If it is still live, it needs no claim: have it run `amalit team session start --force`", sessionID, timeout, sessionID)
}

// defaultWorktreeBranch is the branch a move creates when --branch is not
// given: the worker's lowercase name and the label. A nameless worker's
// displayName is its URN (amalit-server#8876), whose colons make an invalid git
// ref, so there is no default for it (cli#4584).
func defaultWorktreeBranch(displayName, label string) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(displayName))
	if name == "" || strings.ContainsAny(name, ":~^?*[\\ \t") {
		return "", false
	}
	return name + "/" + label, true
}

// untrustedMoveBinding is the refusal of a `team host move` side whose binding was found and not believed (a link, a FIFO,
// another owner with both uids, a loose mode): a move never reads it as no binding or as a free target (cli#4771). nil when the
// binding is trusted or absent.
func untrustedMoveBinding(side, dir string, b delivery.LaunchBindingIdentity) error {
	if b.NotTrusted == "" {
		return nil
	}
	return exitcode.Newf(exitcode.Conflict, "the %s worktree %s has a session binding that is not trusted, so nothing was moved or treated as free: %s", side, dir, b.NotTrusted)
}
