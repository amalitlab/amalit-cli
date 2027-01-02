# macOS reset adapters, stage A (amalit-cli#4431)

Design-as-built. Part of #4431; stage B (the `.amalit/recover.md` file and "done means the recovery ran") is a separate PR that waits on #4576 PR 2's frozen head.

## What it adds

A worker that runs in **Terminal.app** or **iTerm2** on a Mac with **no Orca terminal for it** resets itself, and is woken, through that app's AppleScript interface. The reset's own steps are the Orca path's: the same detached helper, the same checks before it types, the same session-start-hook signal for the recovery line, the same outcomes in the status record and the reset log. What is new is the surface it types through.

- `internal/macterm`: the port (`List`, `ReadScreen`, `Send`, with the meaning the Orca client's have), the scripts, the process census and the handle (`mac:<App>:<tty>:<agent pid>`).
- `internal/cmd/orca/type_at_prompt.go`: the typing engine takes a `Terminals` interface (`*orcaterm.Client` is one, `*macterm.Port` another). No check in it changed.
- `internal/cmd/team/reset_context_mac.go`: finding the terminal (`clearTerminal` tries Orca first, as before, and only when Orca has no terminal for the worker and the agent runs under Terminal.app or iTerm2 does it try the terminal app), the refusals of this path, the host-log line, and the delivery surface.

## Rules it keeps

- **Exact writes.** Only `/clear` + Return, the recovery line + Return, and (delivery) a wake line. Each goes to the tab whose `tty` matches, and only when exactly one tab has it: the count and the write are one script run. The text and the tty are arguments of the script (`x`-prefixed so one that starts with `-` is no option), never part of its source. Text with any control character (a newline included), an interrupt, and (Terminal.app) a no-Return write are refused, and a write goes only while the agent process the handle names still runs on that tty (a tab whose agent just exited is a shell). The write scripts are pinned line by line in a test. No retype on a missing confirmation; a killed script is "may have typed", as Orca's lost reply is.
- **Check before the clear.** Exact tty (one tab), no draft, no dialog, in the parent before the checkpoint is written, with `orcaterm.ReadForReset` over the tab's `contents`. The helper keeps its own looks (the same handle, worktree and process twice, the hook's stamps, the full idle proof where there is no stamp). On iTerm2 a session that is processing is not writable. The recovery line is written on the hook's signal with only the draft and dialog check; with no signal it keeps the full proof and never writes on a timer: that is the helper's existing code, unchanged.
- **Missing grant.** The first Apple Event of every path is a read, so macOS's `-1743` refuses before any write. The command exits 5, names the reason (`grant_missing_terminal` / `grant_missing_iterm2`), the code `-1743` and the one-time step; it is recorded in the reset log (so `team host reset-report` counts it) and as a line in `~/Library/Logs/amalit/host-run.log`. For delivery the host's status record carries it too (`delivery.automation` in `team host status`: app, `-1743`, since when, the setup step), until a list of that app answers. The server's terminal-report reasons have no "grant" value, so no report goes to the server (a server change, not this PR's). The helper checks again before its first write (`grant_missing`, step `check`). A host without the grant lists nothing from that app for delivery. Every script first checks the app is running, so a read never starts a terminal app.
- **Orca unchanged.** Orca's finder runs first and its refusals stand (a draft in an Orca terminal stays a draft). An Orca ancestor, a handle in `ORCA_TERMINAL_HANDLE`, or a platform that is not macOS never reaches the new code.

## Binding the screen to the process

The tab is found by the agent's tty: `ps` gives the agent process's tty and the terminal app gives each tab's `tty`, so the association is the kernel's, not the worktree's or the family's. The terminal's incarnation is the agent's pid and its start time, and the handle carries the pid, so a restarted agent in the same tab no longer matches and the helper stops (`terminal_mismatch`) instead of typing into the new process. Two agent processes on one tty in one worktree read as "another chat here" and stop the same way (the safe side; whether a real Claude Code or Codex session ever shows two such processes is one of the points below).

## Not verified here (no Mac; the real-Mac run is #4142's, with Holger)

That `do script` and `write text` reach the agent's TUI as typed input and Return submits; how `contents` shows an idle prompt on each app (`screenRows` and the blank-row trim are assumptions); iTerm2's `is processing` behaviour on an idle TUI; the first-use grant flow under `ai.amalit.host-run`; that the grant attaches to the amalit binary and not to `osascript`; whether a live session shows one agent process per tty. The tests run the scripts' answers through a fake runner and the real readers over constructed screens. Also open: a consent dialog cannot be ruled out by `osascript` alone (it has no "do not ask" flag); the native call `AEDeterminePermissionToAutomateTarget` with `askUserIfNeeded=false` would, and is left to a follow-up if the QA run shows the dialog.

## Changes after the second review round

- The scripts address a tab by its indexes (`tab ti of window wi`, `session si of tab ti of window wi`), never through a loop variable: `contents of <variable>` dereferences the variable, it is not the tab's property. Written, not run: the real-Mac run is the proof.
- An app is sent an Apple Event only when the process table shows it open (`Tabs`), and the delivery sweep asks an app only when an agent of ours runs in one of its tabs (`Port.Hosts`, through `FindTarget`). So a Mac without iTerm2 never runs a script that names it, and the system's one-time consent question can only appear where the agent the grant is for runs. An unanswered question still reads as a failed script (nothing is written). Whether a consent question can appear for a host-run delivery sweep at all is unverified until the Mac run; a preflight with `AEDeterminePermissionToAutomateTarget` needs cgo and is not done here.
- A write goes only while the agent is in its tty's foreground process group (`ps` stat `+`, not `T`): a Ctrl-Z'd agent is a shell's, and a typed line there would run as a command.
- `Union` returns Orca's error when Orca is installed and does not answer (a partial list would read as "those workers have no terminal"); only a host with no Orca binary lets the terminal apps answer alone. A list that did not ask an app neither sets nor clears its grant warning. `-1728` is no longer read as "not running".
- The agent's directory is normalised to its git worktree root (subdirectory and symlink), and the reset refuses, before the checkpoint, an agent of another worktree (`terminal_worktree_mismatch`).
- A missing grant found by the helper is in the host log as well as the reset record; a delivery line in the host log says it is a wake, not a reset. `ps` runs with `LC_ALL=C`.
- Deferred: the start time in the handle (pid reuse inside one reset is covered by the tty, foreground and family checks), `EnterOnly` (the engine's own Return, not a free write), `FamilyOf` for `node .../cli.js` agents (fails closed).

## Acceptance rows (#4431)

1, 2 reset on Terminal.app / iTerm2: real-Mac run. 3 wake line on each: `Union` routing and `Send` tests, real-Mac run. 4 refusal with `-1743` and no write, recorded in both places: `TestMacResetMissingGrantRefusesBeforeAnyWriteAndRecordsIt4431`. 5 no write on a busy, dialog or non-empty prompt: `TestMacResetRefusesADraftATwinTTYAndAnUnreadableApp4431` and the helper's existing looks. 6 no write to a tab whose tty does not match exactly: the guard in `writeScript`, `TestTextAndTTYNeverEnterTheScriptSource4431`, `TestSendWhenTheTTYIsNotUniqueOrBusyWritesNothing4431`. 7 Orca path unchanged: `TestMacPathDoesNotApplyWhereOrcaOrTheMacAreNotInvolved4431` and the existing suites.

## Third round (BLIND at e10340d4)

- A terminal app whose list fails for another reason than the grant (timeout, script error) is reported to the host log once per ten minutes, not dropped.
- A bare Return, an empty text, and U+2028 / U+2029 are refused; a tab with no tty is skipped; both sides of the worktree comparison are normalised.
- The setup sentence names "the entry macOS lists for amalit (expected to be the terminal app that runs it)": which entry macOS lists, and whether it asks, is confirmed by the real-Mac run.
- Not done, with reason: an opt-in gate for the whole mechanism (F3). Every path is fail-closed (no write unless exactly one tab has the tty, the agent still runs in the foreground, and the check passed), and the merge of this PR waits on QA's run on a disposable Mac. A grant warning for an app whose agents have gone stays in `delivery.automation` until a list of that app answers (F11). Each delivery list reads `ps` more than once (F12).

## Fourth round (BLIND at 4a7e034f)

- Orca's failure no longer stops the terminal apps' agents from being listed (an installed but closed Orca made every Mac wake stop). The list is partial, Orca is reported as unanswered to the host log, and a worker missing from a cycle's list is retried the next. This replaces the round-two rule that returned Orca's error whenever it was installed; the two reviewers' concerns pull in opposite directions, and a missing worker is the reversible one.
- A bare Return (delivery's `EnterOnly`, which submits a line left in the composer) is written again: the script takes an empty payload without `text 2 thru -1` of a one-character argument. An empty text that is not `EnterOnly` stays refused.
- `LC_ALL=C` is set for `ps` only, so `lsof` reports an accented directory as it is.

## The matrix (Xan's steer on the fifth head)

What a list and the reset's finder can meet is pinned in two tables, so a new cell is a row and not a review round: `TestUnionListMatrix4431` (Orca answering or failing x the terminal app closed, open with none of our agents, open with one x the grant given, missing, the script failing: what is listed, told to the host and sent an Apple Event) and `TestMacResetFinderMatrix4431` (ready, grant missing, app not running, script failing, consent pending, tty on no tab or two, a draft: the named refusal, nothing written). The last head still needs the run on a real disposable Mac before merge (QA seat).

## Sixth head (BLIND at 9b31fdc3)

- A list that fails, for Orca or for a terminal app, gives delivery a partial list and one line per ten minutes in the host log (Orca's worded for Orca); a worker missing from a cycle is retried the next. A host with Orca installed but closed logs that line for as long as it stays closed.
- Output of the tab list that is not a tab list at all is a failed read (`ErrScript`), not an empty list. A symlinked home still guards a dotfiles repository. The plain non-git subdirectory is its own directory and is refused if it is not the worktree being reset (`terminal_worktree_mismatch`).
- `lsof` keeps the user's locale (`LC_ALL=C` is for `ps` only); under launchd it may still escape an accented path, which fails closed.
- Real-Mac checklist, added: a bare Return on Terminal.app and on iTerm2 submits a line left in the composer; text plus Return as one write submits in the TUI; which entry the Automation pane lists for a detached helper.
