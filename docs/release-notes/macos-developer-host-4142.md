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
- **Behaviour change for macOS `--config` users:** `worktree.remove` is refused
  where the host cannot tell whether a process works in the tree, the duplicate
  sweep reports `needs-linux` and closes no tab, and `team host move` is refused.
  A host file that asks for a supervised launch is refused on a Mac, naming the
  worker and `launch_via`; a host file with no such worker runs as before.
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
    their paths; with no terminal handle the receipt is `exit-now` as before.
- Not yet run on a real Mac: the real-Mac run is the closing check.
