# `team host move`: an open-session worker to another host (cli#3784)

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
   target host is live and registers the worker.
2. `worktree.create` on the target (skipped when it already registers the
   worktree), then unassign the source and assign the target.
3. Reads the source's desired state: the platform must no longer run the
   worker there, so no relaunch can bring the agent back.
4. Waits until every agent terminal in the worktree is idle with an empty
   composer, twice in a row, and every agent process there is the foreground
process of one of those terminals (the `ORCA_TERMINAL_HANDLE` Orca put in its
environment), so a screen is never evidence for a process it does not belong
to; stops the worktree's agent processes; and takes
   the strict process census the relaunch uses. Only a census of zero prints
   the receipt.

**Target** (on `--to`): checks the receipt, the still-open session, that the
source is not assigned again, and that nothing runs or is bound in the target
worktree; writes a resume claim only if the session is no longer live;
launches through Orca with the host's own launcher profile and
`HADRON_LAUNCHED_WORKER`, so the agent's bare `session start` resumes its own
session (cli#3785); waits for the binding.

The order rule lives in `internal/hostmove`.

## What the receipt proves, and what it does not

The target host cannot observe the source host. The receipt is what the source
run observed at `stoppedAt`; it is not signed, so a hand-written one would be
believed. An agent started by hand on the source after the stop is not seen.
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
- The target uses its own `launcher_profile`, not the assignment's model.
- The per-host worker view is hadron-server#6367.
