# worker.end on a platform-run host (hadron-cli#3948, C4 of hadron-server#5209)

Design as built. Specs: `cor:agt:050:10` (when a short-lived worker's process is stopped; its
short-lived part is Proposed, G7), `cor:agt:020:10` (the handoff before the end), `cor:agt:070:03`
(closed set of typed operations), `cor:agt:070:06` and `:08`.

## Problem

A host that takes its workers from the platform (`host run` with no `--config`) built each worker's
entry with no `End`, no `StopOnEnd` and no lifecycle. `workerEnd` therefore took the "no end prompt is
configured for this worker" branch, stopped nothing and waited the full 15 minutes (seen on orca1, four
times for Taylor and for Tove, 2026-12-06..08).

## What it does (platform path only)

A run with `--config` is unchanged until the epic's X2: the new path runs only when the Config is built
from the platform (`Config.FromPlatform`) **and** the worker has no end argv (`internal/hostpoller/end_platform.go`).

1. **A built-in end prompt.** `builtinEndPrompt` is one line of plain text: write the handoff to a file
   first, then end your own session with `hadron team session end --handoff-file`. It is typed through
   `internal/orcaterm` (list, classify the screen, send), and only where it can be tied to this worker's
   session. Orca's list ties no terminal to a worker or session, and neither a worktree binding nor a
   family identifies the process behind a terminal, so the one terminal a prompt goes to is the one **this
   host launched the worker's agent in, for exactly the session the end names**. With no such agent (a
   host restart forgot it, a session started by hand) nothing is typed, and the wait and the fresh read
   still follow. Before the send: the platform's row must have been read and show that session open, the
   worktree's binding names this worker and session, the terminal is in the worker's worktree and runs its
   family and reads *idle*, Orca's incarnation of the terminal's process equals the one recorded when the host tracked the launch (none recorded: nothing typed; recorded only after the row was read and the pinned process was then checked alive, for the still-tracked agent, and the check repeats right before the send) and is unchanged across a second list,
   and the binding is read once more after the last screen read. A busy or locked terminal is reported
   ("the end prompt was not typed: the terminal is busy") and left alone. The host still ends no session
   and still reports FAILED.
2. **The stop follows the lifecycle.** Before the wait the host reads the worker's row
   (`hostDesiredState`, one worker, host key, no new server field): `lifecycle`, `desired`, `reason`,
   `openSessionId`. A SHORT_LIVED worker not marked leave-alone waits the stop wait (60 s); everything
   else waits the end wait (15 min) and its process is never stopped. A failed read, or no row, is
   long-lived: nothing is stopped.
3. **A fresh read decides the stop.** After the wait the host reads again and stops the process only if
   that read gives the reason `NO_OPEN_TASK` (and no other session of the worker is open). If the session
   has ended the report says so; if not, it says the session did not end. Any other reason (for example
   `HOLDS_TASK`), a lifecycle that is no longer short, leave-alone or a failed read leaves the process
   running, and the report says so and why.
4. **A prompt that was not typed does not shorten the wait**, nor does the agent's exit during it (ruled on LOCAL F2). Before, `workerEnd` set the wait to 0 for a
   stopping worker it could not prompt; on the platform path a merely busy worker would then be stopped
   mid-turn. Here the full wait and the fresh read apply.

The report separates what was seen of the session (ended, still open, replaced by another, or not verifiable
because the read failed) from whether the process was stopped. A worker the platform holds (`LEAVE_ALONE`,
`SWEEP_OFF`) is never stopped.

The stop itself is the existing `stopWorkerProcess` (the launched agent by its group, else the
worktree-scoped scan, both behind the session-binding checks).

## Doubts and decisions

- Stopping after 60 s when the session has not ended is not a ruled fact (#2057 C2a settled it; the spec
  speaks of a session that has ended). It is kept narrow: `NO_OPEN_TASK` only.
- When the session *has* ended but the read gives another reason (a new task opened meanwhile), the
  process is left running: `cor:agt:050:10` keeps a short-lived worker running while any task is open.
- The wait is still a timer, not a poll for the session's end. The existing sweep that stops after an
  agent-ended session (`stop_after_end.go`) still serves only `stop_on_end: always`, so a platform
  worker whose session ends by itself is stopped by its worker.end, not earlier. Teaching that sweep the
  lifecycle is a follow-up.
- One typing attempt: a worker mid-turn when the end arrives is not retried within the wait.
- `stop_on_end: always` (the opt-in for a long-lived worker, #2980) has no place on the platform path;
  X2 needs a platform setting for it or Holger's word that it can go.
- The agentless-end skip line (`agentless-end`, AGENT_PRESENT) that repeats each sweep pass for a live
  agent is **kept**: it is the one trace that the backstop looked and why it did not end the session,
  and a dedupe would need per-worker state beyond this slice.

## Already on main (C3, #3237)

The disk temp under the host's state directory (`DiskTmp`) and the terminal interface from the account
(`TUI`, `account_tool_3227_test.go`). `TestAPlatformWorkersDiskTempIsUnderTheHostsStateDirectory3948`
adds the missing test for the first.

## Wire

`host_relaunch_2060.graphql` and `host_relaunch_worker_2816.graphql` select `lifecycle` (already in the
schema snapshot); `RelaunchWorker.Lifecycle` carries it. `wirePlatformOrca` enables the end prompt with an
Orca terminal client over the delivery Orca binary.
