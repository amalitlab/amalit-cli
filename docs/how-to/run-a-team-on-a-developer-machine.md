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
  (one worktree per worker). The worker's *workdir* is
  `<repository name>/<worktree directory name>` as Orca lists them, for example
  `hadron-cli/jonas-2`: not the bare worktree name, and not a path.
- **The CLI from the amalit tap.** On macOS:

  ```sh
  brew tap amalitlab/amalit-cli
  brew trust --cask amalitlab/amalit-cli/amalit   # Homebrew 5.1.15 or later
  brew install --cask amalitlab/amalit-cli/amalit
  ```

  A machine still on `hadron` v1.x never runs the version check below. Install
  `amalit` first; its first run copies the host credential and state across,
  unless `~/.config/amalit` already exists, in which case the copy is skipped
  (`docs/how-to/move-from-hadron-to-amalit.md`, "If `~/.config/amalit` already
  exists").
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
amalit team host assign <worker> --host <host-id> --workdir <repo>/<dir> --family claude
# for example: --workdir hadron-cli/jonas-2
```

`--workdir` is `<repository name>/<worktree directory name>` (never a path; a
bare worktree name matches nothing and `host doctor` reports
`WORKDIR_NOT_ON_HOST`); `--family` is the agent's family (`claude` or `codex`).
Read the assignments back:

```sh
amalit team host setup --host <host-id>
```

Then, **once for the App, after every host's assignments exist**, switch the App
to take its setup from the server:

```sh
amalit team host setup --source SERVER
```

**This switch is App-wide, not per laptop.** It changes how *every* host of the
App states its workers: under `SERVER` a worker with no assignment, on any host,
is left out and never started. If the App already runs other hosts, check their
assignments first (`team host setup`, without `--host`) and ask the App's
manager before switching. Assigning and switching are the App manager's.
Check what this machine can run:

```sh
amalit team host doctor --host <host-id>
```

It reports Orca, the agent programs on `PATH`, and for each assigned worker
whether its workdir is one worktree Orca knows. Fix what it names before going
on. Two lines exist only on Linux (the user bus and the Orca daemon scope, which
a host needs to relaunch agents); a Mac never sees them, and a delivery-only
Linux host can ignore them.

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
  GitHub could not be read; `skipped` means this is not a release build. With no
  route to GitHub the lookup can delay the start by up to 5 seconds.

`amalit team host run --once` polls once, waits for what it collected and exits.
**It delivers:** it types any due chat or wake into live agent terminals. To check
a setup without delivering anything, use `amalit team host doctor --host
<host-id>` and `amalit team host list`.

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
- `--config` does not run on macOS: a host file names at least one worker, and
  every worker launches through Orca, which macOS refuses, naming the worker and
  `launch_via`. On macOS, run `team host run` with no `--config`.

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
unrecorded and the next reset has not replaced it), or the helper's last word: `cleared`, `blocked_dialog` (a dialog
was up: answer it, then reset again), `clear_not_started`, `trigger_not_started`,
`terminal_mismatch` (another agent terminal shares the worktree, or the terminal
changed), `timeout`, `draft` (text stayed in the prompt box),
`grant_missing` (a Mac terminal app no longer lets amalit control it: see below) or
`helper_not_started`. The record is the file `hadron-team-reset-status.json`
beside the session binding (mode 0600; no screen or prompt text).

A second reset while the first helper is still running starts no second helper;
the pending clear takes the new checkpoint (`--status` names it), and the
command says so on stderr. If the first helper died (its process is gone), the
second reset starts a fresh one at once. If nothing clears after a few minutes,
read `--status`, or type `/clear` (`/new` for Codex) yourself and run
`amalit team session boot-prompt`.

On macOS, if a clear was still waiting when you upgraded the CLI to v2.1.0, a
second reset within the next 15 minutes may start a second helper, and the trigger
may be typed twice. That can happen once, at the upgrade, and no later than 15
minutes after it. (The new CLI cannot tell that the waiting helper is still alive,
because the way it recognises a helper changed in v2.1.0.)

The reset keeps the worker's binding, session and worktree: it is a shed, never
the end of the session.

Things to know:

- **The command exits 0 on this path**, and the receipt says `clear-pending`,
  which is *not* success. A script must read `exit` in the JSON, not the process
  exit code.
- **Host delivery and the helper take no lock against each other.** Each types
  only at an idle, empty prompt and looks again just before typing, but that is
  check-then-type: two typers can both pass the check, and the window is not
  closed. Two orderings matter:
  - *Between the checkpoint and the clear:* a chat batch delivered into the old
    conversation is erased by the clear. The chat itself stays on the server;
    after the boot, read the team chat to its head.
  - *Between the clear and the trigger:* a chat line that lands first in the empty
    prompt is submitted first, so the fresh agent reads it **before** it has
    booted; the helper then waits for an idle empty prompt and types the trigger.
    This is a known gap, not a guarantee of order.
- **An agent whose instructions predate `clear-pending`** (the reset skill, a
  Hadron task, is updated separately; no date is committed here) may not know it
  means "end your turn and run nothing more"; the receipt's text says so.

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
| `team host run` exits 5, "setup source is HOST" | run `team host setup --source SERVER` after the assignments exist. It is App-wide: read step 2 first |
| `team host run` exits 10 | Orca is not on this machine or did not answer |
| a message never arrives | the worker is unassigned, its workdir is not a worktree Orca knows (`team host doctor --host`), a dialog is up, or the prompt box holds text |
| `--status` stays `pending` | the helper is running, or died unrecorded. Wait: the record reads `timeout` after 15 minutes and a new reset then works (a second reset inside the window starts no helper, known gap amalit-cli#4173). To go on now, type `/clear` yourself (`/new` for Codex), then run `amalit team session boot-prompt` |
| `reset-context` exits 5 | text in the prompt box, an open menu, or a screen it could not read; nothing was written |
| `HOST_DELIVERY_ONLY` | a start or end was sent to a delivery-only host; start the chat by hand |

## A plain Mac terminal (Terminal.app or iTerm2, no Orca)

On a Mac where this worker has no Orca terminal, an agent that runs in Terminal.app or iTerm2 resets and is woken
through that app's own scripting interface, by the same helper and with the same checks as above. It needs one setup
step per terminal app, done once by the person at the Mac: System Settings > Privacy & Security > Automation, and
allow the entry macOS lists for `amalit` (expected to be the terminal app that runs it; the real-Mac run confirms which) to control Terminal (and, separately, iTerm2). Amalit does not request it itself. Without it the
reset refuses before anything is written (`grant_missing_terminal` or `grant_missing_iterm2`, code `-1743`), says
this step, and adds a line to `~/Library/Logs/amalit/host-run.log`; the agent stays on its full context. For wakes, `amalit team host status` prints a WARNING for each app that refused (and `--json` lists it under `delivery.automation`) until the grant is given. It types only
into the one tab whose tty is the agent's and only when exactly one tab has it. An upgrade that changes the program's
code signature can drop the grant; the next reset then refuses again and names the step.
