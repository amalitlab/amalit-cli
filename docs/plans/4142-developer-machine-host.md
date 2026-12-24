# A developer machine as a team host (#4142), as built

> **Superseded by amalit-cli#4418:** `session reset-context` no longer ends or signals the agent: it types `/clear` into the worker's own terminal, and refuses before writing when it cannot. The pid pin, exit helper and `exit-now` below describe the earlier design.


Design-as-built for amalit-cli#4142, delivered in three PRs (ruling R7 of the
change-manager gate): **A** #4163 (merged `732ae065`), **B** #4171 (merged
`0c1aa5b5`), **C** this one (documents). The issue closes only after a run on a
real Mac, which is outside these PRs. The user-facing page is
[run-a-team-on-a-developer-machine.md](../how-to/run-a-team-on-a-developer-machine.md).

## The problem

A team's chat and task wakes reach an agent because `team host run` types them
into the agent's Orca terminal. The poller that takes its workers from the
platform (`team host run` with no `--config`) refused every OS but Linux, because
launching, relaunching and ending an agent read `/proc` and Linux process
groups. (A `--config` host file with no worker that launches already ran
elsewhere; it is the one a Mac user with no platform-sourced host could use.) A
developer on a Mac therefore could not receive the team's chat that way, and an agent
they started by hand could not reset its context without ending the process,
which no host would relaunch.

> **Correction (2026-12-20, #4185):** the parenthesis above about a `--config`
> host file is wrong. `--config` does not run on macOS: a host file names at
> least one worker, and every worker launches through Orca, which macOS refuses.
> On macOS the command runs with no `--config`.

Two separable needs:

1. Deliver on a Mac without pretending to launch.
2. Reset a hand-started agent in place.

## PR A: a delivery-only host (#4163)

`team host run` with no `--config` on macOS (and only macOS) now runs
**delivery-only**:

- The launch, end-prompt and relaunch seams are not wired. One `delivery-only`
  event is emitted at start. A `worker.start` or `worker.end` on such a host is
  reported FAILED with the leading code `HOST_DELIVERY_ONLY` and touches nothing.
- Delivery-only is darwin-only. Any other non-Linux OS keeps the
  `OrcaLaunchPlatformError` refusal. Linux is unchanged.
- `worktree.remove` **fails closed** where the occupancy scan has no `/proc`: it
  refuses rather than remove a tree a process may still use. (On Windows the scan
  also answers "nobody" today; filed as amalit-cli#4166, pre-existing.)
- The duplicate-terminal sweep skips with reason `needs-linux` and closes no tab.
  `team host move` is refused.
- A host file (`--config`) that asks for a supervised launch was already refused
  on a Mac and still is, now naming the worker and `launch_via`; a host file with
  no worker that launches ran there before and is now delivery-only in effect, so
  the three bullets above are its behaviour change.

  > **Correction (2026-12-20, #4185):** no host file is delivery-only on macOS,
  > and there was no behaviour change for `--config` users. `--config` does not
  > run on macOS: a host file names at least one worker, and every worker
  > launches through Orca, which macOS refuses. On macOS the command runs with no
  > `--config`.
- At start, on both paths, one `cli-version` event says whether this CLI is the
  latest release (`current`, `outdated`, `unknown`, `skipped`). It never stops
  the host; the lookup is bounded at 5 seconds and not made for a non-release
  build. It is advice: with no route to GitHub the outcome is `unknown`, never a
  wrong `outdated`.

Gate decisions kept: no permanent macOS CI job (the darwin tests were proven in a
temporary job that was removed before the freeze); a host poller is not upgraded
to v2.0.0 (amalit-cli#4145).

## PR B: a clear-based `reset-context` (#4171)

`team session reset-context` keeps its checkpoint, claim and receipt, and picks
its **end** by precedence: **pinned host agent, then a configured exit helper,
then the clear path, then `exit-now`** (R9). The clear path is taken when no pid
is pinned, no exit helper is configured, `ORCA_TERMINAL_HANDLE` is set, and the
OS is not Windows (R10).

On the clear path:

1. The #6368 terminal check runs first (a draft or an open menu refuses with
   exit 5, nothing written), with the same `--no-terminal-check` override.
2. The checkpoint and claim are written. **No relaunch stamp** is written and
   nothing is signalled. The receipt is written first and says
   `"exit":"clear-pending"`, `"relaunch":"none"`, `"promptFile":"none"`. A
   receipt that cannot be written starts no helper.
3. A request file (`hadron-team-reset-request.json`, beside the binding, 0600,
   under the binding lock) names the session, checkpoint, terminal handle and
   worktree. A **detached helper** (the CLI re-run with the hidden
   `--clear-helper`, in its own session, with an allowlisted environment: no
   token, key or agent pid, and not the terminal handle) reads it.
4. `orca.TypeAtEmptyPrompt` (shared with the refusal rule of
   `orca terminal context reset`) waits for an idle, **empty** prompt (idle alone
   is not enough), looks again on a fresh `terminal list` and screen read, and
   types only if both looks agree on handle, worktree, Orca incarnation and
   agent family and no other agent terminal shares the worktree. It never types
   into a dialog and never over a draft. It types the agent's own clear command
   (`/clear`, `/new` for Codex) and requires only Orca's acceptance for it, then
   one trigger line that runs `session boot-prompt` and `session take-checkpoint`,
   for which a started turn is required.
5. The helper writes `hadron-team-reset-status.json` (version 1, 0600, no screen
   text), removes the request and exits; it never outlives 15 minutes.
   `reset-context --status [--json]` reads it: `none`, `pending` (a request
   stands; one older than the bound reads `timeout`), or an outcome:
   `cleared`, `blocked_dialog`, `clear_not_started`, `trigger_not_started`,
   `terminal_mismatch`, `timeout`, `draft`, `helper_not_started`.
6. One helper per worktree; a helper acts only on a request of the bound session.

The session, binding and worktree stay: a shed, never a session end. The
`SessionStart` (`clear`) hook is **documentation only** (R13): the CLI has no
hook-install facility, and the trigger line makes the reset work without it.

Answers recorded in the PR: a self-reset does **not** mark the worker
`resetting` (no server mutation is made); the helper does **not** check for a
dirty tree (a clear touches no files and the recovery prompt runs `git status`).

### Contract change

`reset-context --json` `exit` gains `"clear-pending"`, which is **not** success.
The process **exits 0** on this path, so a script must read `exit` in the JSON;
exit codes are otherwise unchanged (5 for a refused terminal check, 2 for usage). Agents that switch on `exit` must handle it. **The
consumer is updated separately:** the reset skill (the Hadron task
`base-agent-system:tasks:reset-my-context`) is routed by the coordinator, so an
agent on the old skill meets `clear-pending` before its instructions name it.
The receipt text itself tells the agent to end its turn and run nothing more.

### Delivery and the helper

Host delivery and the clear helper take **no lock against each other**. Each
types only at an idle, empty prompt, and looks again just before typing; that is
check-then-type, so two typers can both pass. The helper also refuses when the
terminal's Orca incarnation changed between its looks. Two known windows:

- Between the checkpoint and `/clear`, a chat batch delivered into the old
  conversation is erased by the clear (the chat stays on the server).
- Between the clear and the trigger, a chat line that lands first is submitted
  first and read by the fresh agent **before** it has booted; the helper then
  waits for an idle empty prompt and types the trigger. Order is not guaranteed.

A coordinating lock was not built.

## Limits and known follow-ups

- **Not run on a real Mac.** The remaining unknown is Orca's behaviour for a
  typed slash command (accepted, and whether it reports a started turn); the
  clear step deliberately needs acceptance only.
- amalit-cli#4173 (as built): the request carries `helperPid` and `helperStart`
  (field 22 of `/proc/<pid>/stat` on Linux, `ps -o lstart=` on macOS). A second
  reset reads the request, judges the helper and writes the new request in one
  step under the binding lock, so two resets at the same instant start one
  helper. A helper is **dead** only when its pid is not running or runs with
  another start token (a reused pid); **live** when the token still matches;
  with no pid, no recorded token or a token that cannot be read it is
  **unknown** and the 15-minute age rule judges, as before. A dead helper's
  request is replaced and a new helper starts. While a helper stands, a second
  reset starts none but moves the request's checkpoint to the new node, because
  `take-checkpoint` returns the last one registered; the helper's final record
  names the checkpoint its request holds at the end. The refusal says
  `--status` and `/clear`. Neither path ends the session or rebinds.
- amalit-cli#4166: the occupancy scan answers "nobody" on Windows (pre-existing).
- Cross-repository, named and not done here: the update of the Hadron task
  `base-agent-system:tasks:reset-my-context` (the reset skill) is routed by the
  coordinator, and `cor:agt:050:27` part 3 is drafted by the specs engineer.
