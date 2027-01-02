# macOS reset adapters, stage A (amalit-cli#4431)

Design-as-built. Part of #4431; stage B (the `.amalit/recover.md` file and "done means the recovery ran") is a separate PR that waits on #4576 PR 2's frozen head.

## What it adds

A worker that runs in **Terminal.app** or **iTerm2** on a Mac with **no Orca terminal for it** resets itself, and is woken, through that app's AppleScript interface. The reset's own steps are the Orca path's: the same detached helper, the same checks before it types, the same session-start-hook signal for the recovery line, the same outcomes in the status record and the reset log. What is new is the surface it types through.

- `internal/macterm`: the port (`List`, `ReadScreen`, `Send`, with the meaning the Orca client's have), the scripts, the process census and the handle (`mac:<App>:<tty>:<agent pid>`).
- `internal/cmd/orca/type_at_prompt.go`: the typing engine takes a `Terminals` interface (`*orcaterm.Client` is one, `*macterm.Port` another). No check in it changed.
- `internal/cmd/team/reset_context_mac.go`: finding the terminal (`clearTerminal` tries Orca first, as before, and only when Orca has no terminal for the worker and the agent runs under Terminal.app or iTerm2 does it try the terminal app), the refusals of this path, the host-log line, and the delivery surface.

## Rules it keeps

- **Exact writes.** Only `/clear` + Return, the recovery line + Return, and (delivery) a wake line. Each goes to the tab whose `tty` matches, and only when exactly one tab has it: the count and the write are one script run. The text and the tty are arguments of the script (`x`-prefixed so one that starts with `-` is no option), never part of its source. Multi-line text, an interrupt, and (Terminal.app) a no-Return write are refused. No retype on a missing confirmation; a killed script is "may have typed", as Orca's lost reply is.
- **Check before the clear.** Exact tty (one tab), no draft, no dialog, in the parent before the checkpoint is written, with `orcaterm.ReadForReset` over the tab's `contents`. The helper keeps its own looks (the same handle, worktree and process twice, the hook's stamps, the full idle proof where there is no stamp). On iTerm2 a session that is processing is not writable. The recovery line is written on the hook's signal with only the draft and dialog check; with no signal it keeps the full proof and never writes on a timer: that is the helper's existing code, unchanged.
- **Missing grant.** The first Apple Event of every path is a read, so macOS's `-1743` refuses before any write. The command exits 5, names the reason (`grant_missing_terminal` / `grant_missing_iterm2`), the code `-1743` and the one-time step; it is recorded in the reset log (so `team host reset-report` counts it) and as a line in `~/Library/Logs/amalit/host-run.log`. The helper checks again before its first write (`grant_missing`, step `check`). A host without the grant lists nothing from that app for delivery. Every script first checks the app is running, so a read never starts a terminal app.
- **Orca unchanged.** Orca's finder runs first and its refusals stand (a draft in an Orca terminal stays a draft). An Orca ancestor, a handle in `ORCA_TERMINAL_HANDLE`, or a platform that is not macOS never reaches the new code.

## Binding the screen to the process

The tab is found by the agent's tty: `ps` gives the agent process's tty and the terminal app gives each tab's `tty`, so the association is the kernel's, not the worktree's or the family's. The terminal's incarnation is the agent's pid and its start time, and the handle carries the pid, so a restarted agent in the same tab no longer matches and the helper stops (`terminal_mismatch`) instead of typing into the new process. Two agent processes on one tty in one worktree read as "another chat here" and stop the same way (the safe side; whether a real Claude Code or Codex session ever shows two such processes is one of the points below).

## Not verified here (no Mac; the real-Mac run is #4142's, with Holger)

That `do script` and `write text` reach the agent's TUI as typed input and Return submits; how `contents` shows an idle prompt on each app (`screenRows` and the blank-row trim are assumptions); iTerm2's `is processing` behaviour on an idle TUI; the first-use grant flow under `ai.amalit.host-run`; that the grant attaches to the amalit binary and not to `osascript`; whether a live session shows one agent process per tty. The tests run the scripts' answers through a fake runner and the real readers over constructed screens. Also open: a consent dialog cannot be ruled out by `osascript` alone (it has no "do not ask" flag); the native call `AEDeterminePermissionToAutomateTarget` with `askUserIfNeeded=false` would, and is left to a follow-up if the QA run shows the dialog.

## Acceptance rows (#4431)

1, 2 reset on Terminal.app / iTerm2: real-Mac run. 3 wake line on each: `Union` routing and `Send` tests, real-Mac run. 4 refusal with `-1743` and no write, recorded in both places: `TestMacResetMissingGrantRefusesBeforeAnyWriteAndRecordsIt4431`. 5 no write on a busy, dialog or non-empty prompt: `TestMacResetRefusesADraftATwinTTYAndAnUnreadableApp4431` and the helper's existing looks. 6 no write to a tab whose tty does not match exactly: the guard in `writeScript`, `TestTextAndTTYNeverEnterTheScriptSource4431`, `TestSendWhenTheTTYIsNotUniqueOrBusyWritesNothing4431`. 7 Orca path unchanged: `TestMacPathDoesNotApplyWhereOrcaOrTheMacAreNotInvolved4431` and the existing suites.
