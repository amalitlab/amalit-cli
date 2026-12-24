# macOS developer machines: delivery-only host, and a clear-based `reset-context`

`amalit team host run` (with no `--config`) now runs on **macOS**. It is
*delivery-only*: it types chat messages and task wakes into the agents you start
by hand, and never starts, relaunches or stops one. A worker start or end sent to
it is reported FAILED with the code `HOST_DELIVERY_ONLY`. Other systems that are
not Linux still refuse. The how-to is
[run-a-team-on-a-developer-machine.md](../how-to/run-a-team-on-a-developer-machine.md).

- At start, on every platform, `team host run` prints one `cli-version` event
  (`current`, `outdated`, `unknown` or `skipped`). It is advice and never stops
  the host; with no route to GitHub it can delay the start by up to 5 seconds.
- On a delivery-only host, `worktree.remove` is refused where the host cannot
  tell whether a process works in the tree, the duplicate sweep reports
  `needs-linux` and closes no tab, and `team host move` is refused.
- `--config` does not run on macOS: a host file names at least one worker, and
  every worker launches through Orca, which macOS refuses, naming the worker and
  `launch_via`. On macOS, run `team host run` with no `--config`.
- `amalit team session reset-context` has a second path. For an agent no host
  launched, running in an Orca terminal (`ORCA_TERMINAL_HANDLE` set), with no
  exit helper configured, it writes the checkpoint and claim, signals nothing,
  and a detached helper clears the conversation (`/clear`, `/new` for Codex) at an
  idle, empty prompt and types one line that boots it again.
  - **`--json` `exit` gains `"clear-pending"`, which is not success.** An agent
    that switches on `exit` must handle it: end the turn, run nothing more, and
    read stderr. `relaunch` and `promptFile` are `none`.
  - `reset-context --status [--json]` reports what became of it; the record is
    `hadron-team-reset-status.json` beside the session binding (version 1, mode
    0600, no screen text).
  - Not built for Windows. A pinned host agent and a configured exit helper keep
    their paths at the time of this note (both removed by #4418); with no terminal handle the receipt was `exit-now`, and a reset now refuses before writing.
- **New and not yet run on a real Mac:** both changes were proven by unit tests,
  a native macOS run of the new tests and a fake `orca`. The real-Mac run is the
  closing check.
