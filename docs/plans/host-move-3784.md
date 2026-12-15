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
   worktree), then assign the target and **then** unassign the source. An
   assignment that fails leaves the source assigned, so the same command
   finishes the move; the other order left the worker on neither host.
3. Reads the source's desired state (the platform must no longer run the worker
   there, so no relaunch can bring the agent back), and waits for a new terminal
   report from the source: a host that stops reporting once unassigned keeps its
   agent.
4. Waits until every agent terminal in the worktree is idle with an empty
   composer, twice in a row, and every agent process there is the foreground
   process of one of those terminals (the `ORCA_TERMINAL_HANDLE` Orca put in
   its environment), so a screen is never evidence for a process it does not
   belong to; stops the worktree's agent processes; and takes the strict process
   census the relaunch uses. Only a census of zero prints the receipt.

A failure after the unassign names the `--from-workdir` a repeat run needs.

**Target** (on `--to`): checks the receipt, that this machine's poller is
registered as `--to`, the still-open session and the assignments. Then it takes
a lock on the target worktree (`hadron-host-move.lock` beside the binding, not
the binding lock, which the launched agent needs) and holds it from the binding
read until the new binding, so two runs cannot both launch. Under it: a
worktree already bound to the session succeeds only while an agent runs there;
otherwise nothing may run or be bound. It builds the launch, waits for a
terminal report from the source, stored after this run began, that says no agent
runs there; reads the worktree again, because that wait can take minutes and
something may have been started there by hand; writes a resume claim only if
the session is no longer live;
launches through Orca with the host's own launcher profile,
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

## A platform-run source is refused with `--config`

A host running `team host run` with no `--config` registers what the platform
assigns it. Once the worker is unassigned the server refuses that host's report
(`WORKER_NOT_FOUND`), so the order above could never prove the agent gone. A
source run with `--config` therefore requires, before any write, that the
`--config` poller's state file names `--from` and that no poller of this user
runs without `--config`. A host those two facts miss is caught after the
unassign: no new report arrives, so nothing is stopped, though the assignment
has moved. Such a host is moved off by running the source half without
`--config`.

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

A target run after a `--config` source does not replace a binding an earlier
move left there: it refuses, naming the file, as #3784 did.

A source run that stops nothing undoes only its own target assignment: one the
target already had stays, and the mark with it. `--report-for` bounds the calls
as well as the pauses. The stored credential must name the selected server's
endpoint, and a server URL with userinfo, a query or a fragment is never
printed: the commands carry a placeholder to replace. The server has no conditional leave-alone clear, so a mark
somebody else writes between the command's read and its clear is lost with it.

If the source run is interrupted before it sees the takeover, its binding
stays; remove it before moving the worker back there. A target that takes its
workers from the platform is covered by cli#3903, below.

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
assign, wait for the check-in, create the worktree, then the source half's own
order: unassign and stop from a `--config` source, stop and keep reporting from
a joined one.

**Holding off the target.** The worker's session stays open the whole move, so
the platform issues no start to either host (cor:agt:070:08). The target's own
repair relaunch reads the same desired state as a `--config` host's, through
the host key's relaunch snapshot, and skips a `LEAVE_ALONE` worker
(`internal/hostrelaunch`), and the mark is set before the assignment and kept
until the source's agent is proven gone. No server change was needed: the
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
  again (with `--from-workdir` once a `--config` source has been unassigned): it
  finds the placement, keeps it and goes on. To give up, unassign the target
  first, then clear the mark.
- (b) After the source agent stops, before the target binds: the session is
  open with no agent. Run the target step again with the receipt; nothing is
  undone. A `--config` source has cleared its own mark by then, so the target's
  repair may relaunch the worker first if a binding of the session is there:
  the target run then finds the agent bound and launches nothing, and one that
  appears while it waits for the source's report makes it refuse, and its
  repeat finds it bound.

## The hold on a `--config` source (cli#3826)

The source run assigns the target before it stops the source agent. From that
assignment on, the target's repair relaunch wants the worker there, and a
binding an earlier move left in the target worktree is enough for it to start
an agent beside the running one. So the `--config` source now holds the worker
leave-alone before the assignment, as the joined source does, and clears its
own mark once the census finds no agent.

- The source run clears the mark, not the target run: the source is by then
  unassigned and its agent gone, so there is nothing left to hold back. The
  receipt and the target half do not change, and an older target CLI works.
- The other candidate, stopping the agent before assigning the target, would
  leave the worker assigned nowhere between the two writes, and the assignment
  a repeat run copies would be gone.
- A failure of the assignment itself is undone and the mark cleared, unless the
  target had the worker before the run. Any later failure keeps the mark: the
  agent may still run and the target is assigned.
- The reason names the move (from, to, session), and only a mark reading
  exactly that is cleared: a repeat of the same move takes its hold up again.
  The joined path's reason is unchanged, because its two runs may be different
  CLI versions, so it does not name the target.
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
- A mark that will not clear after the stop is named on stderr; the receipt is
  still printed, since the move can go on.

A person who clears the mark while the source run is between the assignment and
the stop lifts the hold; the run does not read it again. The server has no
conditional clear, so a mark written between the run's read and its clear is
cleared with it (hadron-server#6429; hadron-cli#3832 makes this command use it).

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

On a repeat run after the unassign the only record is the target's, so the
advice for giving up the move leaves the source's family to be filled in.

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

## Not covered

- Linux only (the census).
- The target's model-report Stop hook is not written for a moved agent; a
  `team host run` relaunch writes it.
- A `--config` target uses its own `launcher_profile`, not the assignment's
  model; a platform-run target uses its assignment, as its own poller does.
- The per-host worker view is hadron-server#6367.
