# reset-context: the session hook as the clear-finished signal (cli#4578, design as built)

Status: built against today's `main`; **not frozen**. Depends on #4576 (the recover file and the reset ID it writes), #4577
(reset records) and #4579 (the live harness), none of which are on `main` yet: this change uses its own reset ID
(`resetId` in the helper's request) and prints the pointer line only when `.amalit/recover.md` exists. It rebases when
they land; the live runs wait for #4579's harness and are posted on the PR.

## What it does

1. **`amalit team session hook`** (Claude Code calls it on SessionStart, UserPromptSubmit, Stop; event on stdin). Local
   only, exit 0 on every input, nothing in a directory with no binding, an 800 ms budget on stdin. It stamps
   `hadron-team-reset-signal.json` beside the binding under the binding lock, only for the pending request of the bound
   session: Stop (before the clear was typed) = the turn ended; a prompt after that Stop takes it back (newest stamp
   decides); SessionStart `clear` after the helper typed `/clear` = the clear finished; a prompt after that = a prompt came
   first. It records that it fired in this session (`hadron-team-hook-seen.json`); until then the reset treats it as
   absent. It stores times and the reset ID, never prompt or screen text. It prints one fixed line at SessionStart, only
   for the conversation this reset's clear started (pending reset of the bound session, clear typed, source `clear`),
   and only if the recover file exists.
2. **Install**: `session start` merges three hook entries into `.claude/settings.local.json` of the bound directory (add
   only; a file that is not JSON is left alone and reported), by the running binary's full path, shell-quoted. The
   commands end in `exit 0` so an older binary's exit 2 cannot block a prompt. `session hook --check` / `--install`.
3. **The helper waits for the signal**: it stamps `clearTypedAt` before typing `/clear`, waits up to 60 s for the clear's
   stamp, then types the recovery line after the narrow check (no idle proof). Prompt first: nothing typed. Refusal:
   nothing typed (`draft`, `blocked_dialog`, `refused_after_clear` with `reason`). No stamp in 60 s: `clear_unconfirmed`
   and today's full screen check; never a timer alone. No hook: today's flow.
4. **The narrow check** (`orcaterm.ReadForReset`, `Narrow` step): used by `reset-context` only. A wiring test fails if any
   other file names it.
5. **Refusals waiting cannot cure** (`unrecognized`, `probe_failed`, `orca_unreachable`, `no_terminal`) post once an hour
   per worker and reason to team chat: worker name and reason code only, addressed to the worker it reports to.

## Exactly what no longer refuses (reset-context only)

- Any row **above** the prompt box (tips, tool output, banners, a mail notice) when the turn has ended.
- A message queued behind the turn (Claude Code's `Press up to edit queued messages` hint, by its drawn shape) when it is
  alone in the box.
- After the clear: the recovery line needs no idle proof (a fresh conversation has no turn).

## What still refuses

Text in the box (including the queued hint plus typed text); a menu, question or dialog; plan mode; a row **below** the
box that is no known footer or notice; an unreadable terminal; more than one agent terminal; a usage limit; and, before the
clear, an agent waiting for a background subagent (a captured screen with that row, an empty box and a Stop stamp: no
clear). The helper's re-read before typing stays.

## Not changed

`team push`, chat delivery and `amalit orca terminal context reset` keep today's check; each has a test.

## Not covered / disclosed

- The issue's 23:41Z `unrecognized` acceptance line: #4577's records do not exist yet, so it is neither reproduced nor
  ruled out here; the captured screens in testdata that read `unrecognized` before and `empty` now are the evidence.
- `cleared` is proven by the hook's clear stamp when there is one; on the `clear_unconfirmed` and no-hook paths it still
  means Orca accepted the clear and a turn started, as today (`signal` says which).
- When a worker reports to nobody the notice is posted without an addressee (the App's managers read the chat); a
  managers lookup is not built.
- Codex: no hook, today's flow.
