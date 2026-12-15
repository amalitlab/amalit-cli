# `team host move`: an open-session worker to another host (cli#3784, cli#3790, cli#3903)

Design as built. Gate and spec FIT: hadron-cli#3784. No server change, no new
host operation type, no `worker.start`, no `worker.end`
(cor:agt:070:03, cor:agt:020:03, cor:agt:070:05, cor:agt:070:08).

## One command, run twice

Only the source host can stop its agent without ending the session (no host
operation does that), and only the target can launch an agent for a session
that is already open. So the one command has two halves, chosen by
`--receipt`.

**Source** (on `--from`):

1. Checks, all before any write: the worktree here is bound to this worker and
   an open session (this is what proves the machine is the source); the command
   does not run inside that agent; the App's staffing source is SERVER; the
   source runs from `--config`, not from the platform; the target host is live
   and registers the worker; a terminal report from the source arrives; and the
   agent is proven idle (step 4's proof), so a busy one changes nothing.
2. `worktree.create` on the target (skipped when it already registers the
   worktree; needs `--repo`, see "A target worktree that is missing" below), mark the worker leave-alone, then assign the target. The source
   **stays assigned**: see "One order for every source" below.
3. Reads the source's desired state: held, the platform must no longer run the
   worker there, so no relaunch can bring the agent back.
4. Waits until every agent terminal in the worktree is idle with an empty
   composer, twice in a row, and every agent process there is the foreground
   process of one of those terminals (the `ORCA_TERMINAL_HANDLE` Orca put in
   its environment), so a screen is never evidence for a process it does not
   belong to; stops the worktree's agent processes; and takes the strict process
   census the relaunch uses. With a census of zero it clears the stopped
   agent's screen (below) and prints the receipt.

A run that stopped nothing takes its own target assignment off again, then its
mark. After the stop both stay, for the target run.

**Target** (on `--to`): checks the receipt, that this machine's poller is
registered as `--to`, the still-open session and the assignments. Then it takes
a lock on the target worktree (`hadron-host-move.lock` beside the binding, not
the binding lock, which the launched agent needs) and holds it from the binding
read until the new binding, so two runs cannot both launch. Under it: a
worktree already bound to the session is done while an agent runs there; a
binding of it with no agent is replaced. It builds the launch, waits for a
terminal report from the source, stored after this run began, that says no agent
runs there; reads the worktree again, because that wait can take minutes and
something may have been started there by hand; keeps the accepted receipt,
unassigns the source and clears the mark; writes a resume claim only if the
session is no longer live; looks at the worktree once more, as this host's own
repair may act once the mark is off; launches through Orca with the host's own launcher profile,
`HADRON_LAUNCHED_WORKER` and `HADRON_LAUNCHED_SERVER` (this CLI's server), so
the agent's bare `session start` resumes its own session (cli#3785); and waits
for the binding.

The lock covers other `team host move` runs. The target's own poller relaunches
only a worktree that is already bound. A platform start for an assignment is
refused while the session is open (cor:agt:070:08, V16, built in hadron-server's
`launch.ts`). A manager's own `worker.start` (cor:agt:070:05) is refused by the
server only while the session is live; the target's poller also refuses it
while the move lock is held (cli#3809), reporting the start failed with a reason
that names the move, so the manager starts again after the move. That poller
tests the kernel lock, not the file (the file stays after every move): it takes
a shared lock without waiting and drops it at once, creating and keeping
nothing. A move that meets that instant waits for it: `LockMove` retries for up
to two seconds before refusing, so a probe stalled longer than that (a
suspended poller) makes the move refuse with its usual "another `team host
move`" message, and the move is run again; nothing launches twice. The same
bounded wait means a second move run is refused only after two seconds, or
takes the lock if the first run released it within them, which is the same as
starting after it. Two starts are still not covered: a start by hand,
which no lock refuses, and a manager's start whose poller read the lock before
this run took it. That start can still enter the target between its read and
its launch, and the gap is not an instant: after the read the poller checks its
own agents, runs the occupancy scan, resets the workspace for a worker with
`reset_on_start` (a git fetch and checkout) and only then launches through Orca.
A guard held through the launch would change the lock's contract and the
move's own sequence, and is left out of cli#3809 by decision.

The order rule lives in `internal/hostmove`.

## One order for every source (cli#3903)

The first version had a `--config` source unassign itself, then wait for a new
report from its own host before it stopped the agent. That rested on "a
host.yaml host keeps listing the worker after the unassign", which is not so:
with staffing source SERVER, the only one this command supports, the server
leaves every unassigned worker out of a registration, whatever file the host
runs from, and the poller registers on every poll. The sweep reports registered
workers only and the server refuses any other. So both the source run and the
target run could only finish if a report came in before the source's next
check-in. QA met this on cli#3930 with a real poller; the tests had not, because
their fake kept reporting. The fake now drops an unassigned worker.

Every source therefore takes cli#3790's order: hold, assign the target, stop the
agent, stay assigned. The target run unassigns the source once it has the
report. What differs is only who reports: a `--config` host's health sweep, or
the joined source run itself.

- **Never two agents.** The mark stands from before the assignment until the
  target run has accepted the report and unassigned the source. The source is
  assigned and bound with its agent stopped in that time, and its repair skips a
  `LEAVE_ALONE` worker as the target's does.
- **The mark** is cleared by the target run, and only when its reason reads
  exactly as a source run writes it for the receipt's source host and session.
  Any other mark stays, and the run says so.
- **A repeat after the unassign** goes by the receipt saved when the report was
  accepted, and waits for no other.
- **Older runs.** A version 1 receipt is refused at once with the steps to go on,
  unless the agent already runs on the target, which is a finished move. A
  source an older run unassigned is refused before any write, naming the assign
  that restores it; the repeat then replaces the older run's mark with its own,
  since no target run would clear that one. A version 2 receipt of a `--config`
  source reads as a joined source's, so an older target CLI completes it too.

## The stopped agent's tab (cli#3903)

The health sweep judges a terminal by its screen. QA's stand-in agent left its
idle screen up when it was stopped, the sweep reported `locked/unrecognized`,
and the target run refused. Real agents, stopped the same way
(`internal/orcaterm/testdata/stopped-agent-3903`):

| Started by | Stopped by | The tab |
|---|---|---|
| the host poller (the agent replaces the shell) | SIGTERM or SIGKILL | gone |
| typed into a shell, Codex or fullscreen Claude Code | SIGTERM | a shell prompt: `bare_shell` |
| typed into a shell, inline Claude Code (`tui: default`) | SIGTERM | its screen stays: `locked` |
| typed into a shell, either | SIGKILL, after 5 s without an answer | its screen stays: `locked` |

So the source run, after a census of zero and before the receipt, closes a
terminal of the worktree that the agent ran in (step 4's proof names it) or that
still shows an agent, unless it reads as a shell. It gives the tab three looks
to settle, and closes it only if Orca names no agent in it, its own shell is
alone in front, and one more census is still zero. The shell is found in `/proc`
by the `ORCA_TERMINAL_HANDLE` in its environment; what runs beside it is counted
by the terminal device in `/proc/<pid>/stat`, so a process without that variable,
or with an unreadable environment, counts too. A process whose stat cannot be
read, or the handle on two terminals, means no. Otherwise it looks again, and after ten looks
fails without a receipt; the worker stays held and assigned, and the run is
repeated. A background job of that shell ends with the terminal. A terminal that
shows neither a prompt nor an agent is somebody's own: it is left and named.

The target's rule is unchanged: a source that reports `locked` is refused. The
sweep's reading is unchanged too, since a screen alone can not tell a dead agent
from a live one.

## A platform-run source is refused with `--config`

A platform poller sends no report for an idle worker, so with `--config` the
target would wait for one in vain; the joined source run sends them itself. A
source run with `--config` therefore requires, before any write, that the
`--config` poller's state file names `--from` and that no poller of this user
runs without `--config`.

## Moving off a platform-run host (cli#3790)

The source half has no `host.yaml`. The stored host credential for `--from`
says this machine is that host; the worktree comes from the assignment and
Orca's lists, built as a platform poll builds it.

A platform poller sends no terminal report for an idle worker (only
`team health sweep`, which needs `--config`, a relaunch repair and
`no_screen` send one), so the source half sends them itself.

1. `worktree.create` on the target, then mark the worker leave-alone, then
   assign the target. The mark comes first because a target that kept a binding
   from an earlier move would relaunch the worker as soon as it is assigned.
2. Read back that the source's desired state no longer runs the worker, prove
   the agent idle, stop it, take the census, print the receipt (version 2).
3. Keep running: every few seconds take the census again and report
   `dark`/`no_agent` with the host key, until the worker is no longer assigned
   to the source. Then remove the source's own binding.
4. The target half waits for one of those reports stored after it began, saves
   the accepted receipt beside its poller's state, unassigns the source,
   removes a binding left in its worktree, clears the mark and launches.

The mark is cleared only while its reason reads exactly as this command wrote
it. A failure before the stop unassigns the target and then clears the mark; a
failure after it leaves both, so neither host relaunches.

A source run that ends early with the worker still held (timeout, Ctrl-C, a
failed step) exits with the two commands that give the worker back, the
target's assignment first. A report refused `WORKER_NOT_FOUND` after the source
assignment is gone is the normal end; any other refusal ends the run.

The saved receipt is what lets the target run again after the unassign, when
the source can report no more. It is removed once the agent has bound.

The printed commands name the run's App and server, so they work from a shell
with no binding. A receipt that cannot be printed ends the run like any other
early end.

A source run that stops nothing undoes only its own target assignment: one the
target already had stays, and the mark with it. `--report-for` bounds the calls
as well as the pauses. The stored credential must name the selected server's
endpoint, and a server URL with userinfo, a query or a fragment is never
printed: the commands carry a placeholder to replace. The server has no conditional leave-alone clear, so a mark
somebody else writes between the command's read and its clear is lost with it.

If the source run is interrupted before it sees the takeover, its binding
stays; a later move back replaces it. A target that takes its
workers from the platform is covered by cli#3903, below.

## A target worktree that is missing (cli#3946)

A host that runs from a host.yaml used to register every worktree the file
lists, on disk or not, so the source run skipped the creation and stopped the
agent, and the target run then found no directory. The fix is in the
registration, since the platform also starts workers by it (cor:agt:070:01,
cor:agt:070:08): at every check-in the poller leaves out a worktree that is not
a directory on disk (`onDisk`, `internal/hostpoller/worktree_on_disk.go`), says
so once (`worktree-absent`), and registers it from the check-in after it appears
(`worktree-present`). One it could not check (permissions, I/O) is left out
too, since the host cannot say it exists, and is said apart
(`worktree-unchecked`): it may be there, so creating it is not the fix. These
events follow a registration that succeeded, and the poller remembers only the
worktrees of that registration. They say what the host found on disk; a worker
the platform left out of it has its own event (`worker-refused`). A plain directory counts (cli#1989). `team host status`
lists the ones left out. Only the registration changes: the poller's own checks
for creating, ending and removing still read the configured list. A
platform-run host registers what Orca lists, as before.

The move creates a worktree only when asked with `--repo`. Without it the run is
refused before its first write in both cases where it might be needed:

- the target has the worker and does not register the worktree;
- the target does not have the worker yet. Only a host that has the worker
  registers its worktrees, and finding out would take the mark and the
  assignment. So `--repo` is needed here even if the worktree is there, and is
  then not used. Before cli#3946 such a run assigned, found out, and undid.

A registration can be one check-in old, so the target run looks at the disk
itself and refuses with nothing changed. The way on is the source run again with
`--repo` after the target's next check-in, which finds no agent to stop, has the
worktree created and prints a new receipt.

## Moving onto a host that takes its workers from the platform (cli#3903)

Under a server-held setup a host registers only the workers it is assigned,
from its next check-in on (hadron-server#4222), whether it runs from a
host.yaml or from the platform. The preflight's "the target registers this
worker" therefore needs the assignment first, and a host with no host.yaml has
no file to add the worker to. So the preflight tells three cases apart:

- **Registered there** (assigned, and checked in since): as before.
- **Assigned there, not registered yet**: refused before any write, saying the
  worker is placed and the target has not checked in since, with its poll
  interval; run it again after the next check-in. This is what Hugo met on
  2026-12-14: the assignment was seconds old and m1 polls every 30 s. A pin in
  both orders settles it: on `main`, a placement the target had checked in with
  passed the source preflight, and only the target half failed (it required
  `--config`).
- **Neither**: the run goes on, and places the worker itself, under the hold.

For the last case the source half gains one step, `Placed`, run right after
`Assign` in both source kinds and undone like a failed assignment: it reads the
registrations until the target lists the worker (bounded by `--timeout`, which
also bounds the worktree creation), and only then issues `worktree.create`,
because a platform-run host refuses that operation for a worker it has not been
assigned ("the worker is not configured on this host"). The order is hold,
assign, wait for the check-in, create the worktree, stop.

**Holding off the target.** The worker's session stays open the whole move, so
the platform issues no start to either host (cor:agt:070:08). The target's own
repair relaunch reads the same desired state as a `--config` host's, through
the host key's relaunch snapshot, and skips a `LEAVE_ALONE` worker
(`internal/hostrelaunch`), and the mark is set before the assignment and kept
until the target run takes over. No server change was needed: the
platform-run poller's relaunch is wired with the same source (`wirePlatformOrca`).
The repair also needs a usable binding of the session in the target worktree,
which a fresh worktree does not have.

**The target half without `--config`.** `--receipt` with no `--config` is the
target half on a platform-run host. The host credential `team host join` stored
for `--to` is what says this machine is that host (as for a joined source and
`--from`); nothing is sent with it. Once the target's assignment is read, the
config is built from it and Orca's lists as that host's own poll builds it
(`BuildPlatformConfig`, in the host's state directory), so the worktree, the
move lock, the takeover proof and the launch's run state are the ones that host
uses. The launch uses the assignment's profile, with the account resolved
through the host's accounts file as its relaunch resolves it
(`MovedPlatformLaunchSpec`), and the agent resumes the open session with no
`--as`, as before. A machine holds one host credential per server and App, so a
machine that is both hosts is not a case.

**Interrupted runs.**

- (a) After the placement, before the source agent stops: the mark stands and
  the source agent runs, so nothing starts on the target. Run the source step
  again: it finds the placement, keeps it and goes on. To give up, unassign the
  target first, then clear the mark. (A run that can still act undoes both
  itself; only a killed one, or one whose undo failed, leaves this state.)
- (b) After the source agent stops, before the target binds: the session is
  open with no agent, and the mark stands until the target run takes over. Run
  the target step again with the receipt, also when the source is already
  unassigned; nothing is undone. Once the mark is off the target's repair may
  relaunch the worker before the run does: the run finds the agent bound and
  launches nothing.

## The hold on a `--config` source (cli#3826)

The source run assigns the target before it stops the source agent. From that
assignment on, the target's repair relaunch wants the worker there, and a
binding an earlier move left in the target worktree is enough for it to start
an agent beside the running one. So the `--config` source now holds the worker
leave-alone before the assignment, as the joined source does. Since cli#3903 the
mark is the same one and the target run clears it, as above.

- The other candidate, stopping the agent before assigning the target, would
  leave the stopped worker assigned to the source alone: a failure there has to
  be told apart from a finished stop on every repeat.
- A failure before the stop is undone and the mark cleared, unless the target
  had the worker before the run.
- A source run of either kind is refused while a move's mark stands and a host
  besides --from and --to has the worker (cli#3835). That host is an unfinished
  move's target. A second move would assign another one beside it and, from a
  joined source, release the mark as its own. Any move's mark counts, told by
  its opening words; a person's mark does not. It is checked before the first
  write, before the worktree is asked for, and at the hold, on the same read of
  the mark the hold takes up. A run refused for a move that appeared after it
  asked for the worktree leaves that worktree, and has changed no assignment or
  mark. With several
  other hosts holding the worker, all but the one to finish on come off first.
  The server has no
  conditional write, so a move that marks between this run's read and its
  write, or has marked and not yet assigned, is not seen.
A person who clears the mark while the source run is between the assignment and
the stop lifts the hold; that run does not read it again, and the target run
refuses a worker no longer marked. Every clear this command sends names the
mark it means (`expectedLeaveAloneAt`, hadron-server#6429, hadron-cli#3832): the
time the server answered its own set with, or, in a run that has no such answer
(the reply was lost, or it is the target run), the time of the read that matched
the mark's reason. A mark written after that is left, and the run says so and
goes on; the same reason text written again by someone else is told apart by its
time where the run has its own answer, and is not where it has only the read
(the receipt is unchanged). A server without the field refuses the clear and
the mark stays: there is no plain clear to fall back on, and the error names
`team worker leave-alone <worker> --off`. A mark the server gives no time for is
not cleared either.

## A target that already had the worker (cli#3828)

Its assignment is its own: family, model, effort, account profile and worktree.
The source run writes nothing over it, so there is nothing to put back when the
run gives up, and a successful move keeps it too. The one exception is a
`--workdir` that names another worktree: that is written with the target's own
profile (a replace clears every profile field it is not sent, so all are sent),
and it stays if the run fails. Restoring after the fact was not chosen: it needs
a second write that can fail or never run.

Writing nothing means the run depends on an assignment read before the
confirmation prompt, so `Assign` reads it again, before the skip and before the
`--workdir` write. Removed with the source still assigned: the run stops and
clears its own mark. Removed with no source assignment (an earlier run removed it
and did not stop the agent): the mark stays, or the next assignment would launch
a second agent. Changed in any field: it stops
and keeps the mark, as for any target that already had the worker. A removal or
change after that second read is not seen; closing that needs a conditional
write on the server.

A host credential for `--from` stored for another server is refused naming
`--server`. Fixed text: neither URL is printed.

## What the receipt proves, and what it does not

The receipt is what the source run observed at `stoppedAt`; it is not signed,
so the target also requires the source's own later report before it launches. An agent started by hand on the source after the stop is not seen.
The source keeps its worktree and binding, so the move can be undone by
assigning the worker back.

## Residual

The idle proof and the stop are two acts: an agent that starts work, or a new
agent started, between the second read and the signal is stopped with it. The
census after the stop still decides whether a receipt is printed.

## A refused census (hadron-cli#3949)

The strict census refuses when a process starts, ends or changes while it reads
`/proc`, which says nothing about the worker. So every step of a move that takes
one, and the read of which terminal each agent runs in, takes a whole new one
after a refusal, 3 in all and 20 ms apart, as the relaunch loop does. Any refusal
is taken again, since its error does not reliably tell the cause; nothing of a
refused census is used; and after the third the step fails as it did before.
Two places look again by themselves as well. Closing the stopped agent's tab
takes one census per look, so its 8 closing looks are not multiplied. A joined
source's reporting takes up to 3 per report, and a report that fails is tried
again at the next interval until `--report-for` ends, as before.

## Not covered

- Linux only (the census).
- The target's model-report Stop hook is not written for a moved agent; a
  `team host run` relaunch writes it.
- A `--config` target uses its own `launcher_profile`, not the assignment's
  model; a platform-run target uses its assignment, as its own poller does.
- The per-host worker view is hadron-server#6367.
