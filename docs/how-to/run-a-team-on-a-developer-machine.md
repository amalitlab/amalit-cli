# Run a team on a developer machine (macOS or Linux)

This page puts one developer machine into a team App's host set, so the team's
chat messages and task wakes are typed into the agents you start **by hand** in
Orca terminals, and those agents can reset their own context in place.

What it does and does not do on a Mac:

- **It delivers.** `amalit team host run` types chat batches and task wakes into
  the agent terminals of the workers assigned to this host.
- **It does not launch.** On macOS the host is *delivery-only*: it never starts,
  relaunches or stops an agent, and it cannot move a worker to another host. You
  start each worker's chat yourself, in its own worktree.
- **A reset clears, it does not exit.** `amalit team session reset-context` in a
  hand-started chat clears that conversation and boots it again from a
  checkpoint (step 7).

On Linux the same host can also launch workers (see `amalit team host run
--help`); this page covers the part both share and the parts a Mac needs.

> **Not yet checked on a real Mac.** PRs A and B were proven by unit tests, a
> native macOS CI run of the new tests and a fake `orca`; a real-Mac run is the
> closing check of the work and is still to come. Where a step depends on Orca's
> real behaviour it says so.

## Before you start

- **Orca** running, with the repository open and a worktree for each worker
  (one worktree per worker; the worktree's name is the worker's *workdir*).
- **The CLI from the amalit tap.** On macOS:

  ```sh
  brew tap amalitlab/amalit-cli
  brew trust --cask amalitlab/amalit-cli/amalit   # Homebrew 5.1.15 or later
  brew install --cask amalitlab/amalit-cli/amalit
  ```

  A machine still on `hadron` v1.x never runs the version check below. Install
  `amalit` first; its first run copies the host credential and state across
  (`docs/how-to/move-from-hadron-to-amalit.md`).
- **Sign in** as someone who manages the App: `amalit auth login`.
- A server of hadron-server **0.47.0 or later** (a host with no `--config`
  takes its workers from the platform).

## 1. Make the machine a host, once

```sh
amalit team host join --app <root>:<slug> --label "my laptop"
```

`join` records the host on the server and stores its key in this machine's host
credential store. The key is never printed. It prints the host id. **`join` does
not assign any worker to the host**; that is step 2.

## 2. Assign each worker to this host

A host with no `--config` runs only the workers the App placed on it, and
delivery types only into **assigned workdirs**. For each worker:

```sh
amalit team host assign <worker> --host <host-id> --workdir <worktree-name> --family claude
```

`--workdir` is the Orca worktree's name (never a path); `--family` is the
agent's family (`claude` or `codex`). Read the assignments back:

```sh
amalit team host setup --host <host-id>
```

Then, **once, after the assignments exist**, switch the App to take its setup
from the server:

```sh
amalit team host setup --source SERVER
```

The order matters: under `SERVER` a worker with no assignment is left out. Both
steps are the App manager's. Check what this machine can run:

```sh
amalit team host doctor --host <host-id>
```

It reports Orca, the agent programs on `PATH`, and for each assigned worker
whether its workdir is one worktree Orca knows. Fix what it names before going
on. (The Linux-only lines, the user bus and the Orca daemon scope, only matter
to a host that launches.)

## 3. Run the host poller, by hand, in its own Orca terminal

Open a terminal in Orca that is **not** an agent's, and run:

```sh
amalit team host run
```

Leave it running; it polls the server and delivers. Give it a terminal of its
own, not an agent's: it is a long-running process, and an agent's terminal is
where you reset or restart that agent. At start it prints two events:

- `delivery-only`: this host will not launch, relaunch or stop agents. On a Mac
  that is expected. A `worker.start` or `worker.end` sent to it is reported
  FAILED with `HOST_DELIVERY_ONLY`, which is why you start the chat by hand.
- `cli-version`: whether this CLI is the latest release (`current`, `outdated`,
  `unknown` or `skipped`). It is advice and never stops the host. `unknown` means
  GitHub could not be read; `skipped` means this is not a release build.

`amalit team host run --once` polls once, delivers what it collected and exits;
use it to check a setup.

A host does not run itself: after a restart of the machine or of Orca, start
`team host run` again.

## 4. Start each worker's chat by hand

In Orca, in the worker's worktree, start the agent (`claude` or `codex`) and
bind it as the worker:

```sh
amalit team session whoami --check     # is this worktree already bound?
amalit team session start --as <worker>
```

`amalit team session start --help` has the full order (resuming an open
session, a worker that writes no code, and so on). The host now types the
worker's chat and task wakes into this terminal.

### The first run in a fresh worktree

A fresh worktree makes Claude Code ask **"Trust this repository?"** once. The
host never types into a dialog (it classifies the screen first), so a message
that arrives while the dialog is up waits. Answer it by hand, once per worktree.
The same holds for an expired login.

## 5. What the host leaves alone

On a delivery-only host:

- `worktree.remove` is refused where the host cannot tell whether a process
  still works in the tree; remove the worktree yourself.
- `team host move` is refused.
- The duplicate-terminal sweep reports `needs-linux` and closes no tab.
- A host file (`--config`) that asks for a supervised launch is refused on a Mac,
  naming the worker and `launch_via`. A host file with no worker that launches
  runs as it always did.

## 6. Check the host

```sh
amalit team host list              # which hosts check in, whether live, and their workers
amalit team host setup --host <host-id>   # the assignments in effect
```

## 7. Reset a worker's context

A worker that you started by hand resets itself with:

```sh
amalit team session reset-context
```

In an Orca terminal (`ORCA_TERMINAL_HANDLE` is set) with no host-launched pid
and no exit helper configured, this takes the **clear path**:

1. It writes the checkpoint note and the resume claim. No relaunch stamp is
   written; nothing is signalled or ended.
2. The receipt says `"exit":"clear-pending"`. **That is not success.** The agent
   ends its turn and runs nothing more. Read stderr too: if the helper could not
   start, it says so there and the agent types `/clear` (`/new` for Codex) itself.
3. A detached helper waits until the terminal is idle at an **empty** prompt,
   types the agent's clear command, waits again, and types one line that runs
   `amalit team session boot-prompt` and then `amalit team session take-checkpoint`.
   It never types over a draft or into a dialog and gives up after 15 minutes.

What became of it:

```sh
amalit team session reset-context --status --json
```

`outcome` is `none` (nothing recorded), `pending` (the helper is running, or died
unrecorded), or the helper's last word: `cleared`, `blocked_dialog` (a dialog
was up: answer it, then reset again), `clear_not_started`, `trigger_not_started`,
`terminal_mismatch` (another agent terminal shares the worktree, or the terminal
changed), `timeout`, `draft` (text stayed in the prompt box) or
`helper_not_started`. The record is the file `hadron-team-reset-status.json`
beside the session binding (mode 0600; no screen or prompt text).

The reset keeps the worker's binding, session and worktree: it is a shed, never
the end of the session.

> **To confirm on a real Mac:** that Orca accepts `/clear` as a typed line and
> that the helper then types the trigger. If it did not, the record says
> `clear_not_started` and no trigger is typed.

### Optional: a `SessionStart` hook

The trigger line already boots the cleared context, so the reset works without
any hook. If you also want Claude Code to read the boot prompt **whenever** a
conversation is cleared (including by hand, without a reset), add this to the
worktree's `.claude/settings.json`:

```json
{
  "hooks": {
    "SessionStart": [
      {
        "matcher": "clear",
        "hooks": [{ "type": "command", "command": "amalit team session boot-prompt" }]
      }
    ]
  }
}
```

The CLI installs no hook and has no installer for one. `boot-prompt` is read-only,
and on a worktree with no binding it exits 2 and says so. How Claude Code shows
that failure from a hook, and the snippet itself, have not been run against a
real Claude Code `SessionStart` yet.

## Troubleshooting

| You see | It means |
| --- | --- |
| `team host run` exits 3 | no joined host (run `join`), or the key no longer answers (`join --replace`) |
| `team host run` exits 5, "setup source is HOST" | run `team host setup --source SERVER` (after the assignments) |
| `team host run` exits 10 | Orca is not on this machine or did not answer |
| a message never arrives | the worker is unassigned, its workdir is not a worktree Orca knows (`team host doctor --host`), a dialog is up, or the prompt box holds text |
| `reset-context` exits 5 | text in the prompt box, an open menu, or a screen it could not read; nothing was written |
| `HOST_DELIVERY_ONLY` | a start or end was sent to a delivery-only host; start the chat by hand |
