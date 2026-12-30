# Reset records: a log of every reset and refusal, with its step (amalit-cli#4577)

Design as built. Phase 1 of the reset playbook (#4575). Gate: Xan's re-gate, CHECKED T1
(issuecomment-8143599992). It builds on #4576 PR 1 (#4602: the classified `orca` replies). The
reset ID arrives with #4576 PR 2, and #4578 (the session hook) reads these records, so the shapes
below are a contract.

## Why

`hadron-team-reset-status.json` holds only the last outcome, and a refusal before anything was
written left nothing at all. The record also did not say which step a reset reached, or what Orca
answered. #4575's evidence took transcripts and a code read to recover what these records now say
directly.

## Files, all beside the session binding (the git dir, or `.hadron-team` in a plain directory)

| file | mode | holds | bound |
|---|---|---|---|
| `hadron-team-reset-log.jsonl` | 0600 | one JSON line per attempt (below) | the newest 200 entries, none older than 90 days |
| `hadron-team-reset-unmatched.jsonl` | 0600 | `{"at","row"}`: the screen line the classifier could not match | the newest 20 |
| `hadron-team-reset-status.json` | 0600 | the last outcome, unchanged, plus `step` | one record |

Every write happens under the binding's lock. Each append rewrites the file atomically with the
bound applied, so a file cannot grow past its bound. A line that does not parse is dropped at the
next write.

**The log holds no screen text, no prompt text and no path beyond the binding's own.** The
unmatched row is screen text, so it lives only in its own file. It is never printed, never in any
`--json`, never in a chat line and never in the log. The log entry says only `"unmatchedKept":
true`.

## The log entry (version 1)

```json
{"version":1,"resetId":"","startedAt":"…","finishedAt":"…","worker":"Jonas","sessionId":"…",
 "checkpoint":"…","step":"recovery_line","outcome":"not_recovered","reason":"timeout","orcaCode":"",
 "calls":[{"step":"clear","class":"accepted","stages":["accepted","turn_started"],"exitCode":0,"ms":2140}],
 "recovery":{"waitedOn":"screen","events":[]},
 "agent":{"tool":"claude-code","version":"2.1.358"},"cli":"2.3.0","sessionHook":false,
 "unmatchedKept":false}
```

- **`resetId`** is empty until #4576 PR 2 mints one. The helper copies it from the request, so
  nothing here migrates when PR 2 lands. The report counts entries with no ID as "before IDs".
- **`step`** is the last step the attempt reached:
  - `check`: the terminal check before anything is written;
  - `turn_end`: waiting for an idle, empty prompt before the clear;
  - `clear`: the clear was sent and refused;
  - `recovery_line`: the clear went through, and the recovery line did not;
  - `recovery`: the recovery line was typed.
- **`outcome` and `reason`:**

  | outcome | step | reason |
  |---|---|---|
  | `refused` | `check` | the refusal code (`draft`, `menu_or_question`, `unrecognized`, `no_terminal`, …) |
  | `helper_not_started` | `turn_end` | (empty) |
  | `blocked_dialog`, `draft`, `terminal_mismatch`, `timeout` | `turn_end` | (empty) |
  | `clear_not_started` | `clear` | (empty); Orca's code is in `orcaCode` |
  | `not_recovered` | `recovery_line` | the helper's outcome: `trigger_not_started`, `blocked_dialog`, `draft`, `terminal_mismatch` or `timeout` |
  | `trigger_unconfirmed` | `recovery_line` | (empty): the recovery line's reply was lost, so it may have been typed |
  | `clear_unconfirmed` | `recovery` | (empty): the recovery line went through, and the clear's reply was lost |
  | `cleared` | `recovery` | (empty) |

  `not_recovered` and `clear_unconfirmed` are distinct outcomes, and the report counts them apart
  from `cleared`.
- **`calls`** lists each `orca terminal send` the helper made (the clear, then the recovery line).
  Each call records:
  - its class: `accepted`, `refused`, `killed`, `exec_failed` or `malformed`, as in #4576 PR 1;
  - Orca's stages, and Orca's code when it refused;
  - `exitCode`: the process's exit status, null when the call was killed or never ran;
  - `ms`: how long the call took.

  The screen reads between sends are polls and are not listed.
- **`recovery`** is present once the clear went through. `waitedOn` is `screen` (the full screen
  check) until #4578's hook lands, which will write `hook`. `events` stays empty until #4576 PR 2
  records `boot-prompt` and `take-checkpoint` for the reset's ID.
- **`agent`** is read from the agent's own `AI_AGENT` (`claude-code_2-1-358_agent` becomes
  `claude-code` and `2.1.358`), and is empty when that is unset or malformed. **`cli`** is the
  displayed CLI version. **`sessionHook`** is `false` until #4578 installs one.

## Where entries are written

- `reset-context` writes one entry when its terminal check refuses, before anything else.
  Without a readable binding (`no_binding`) there is nowhere to write it, and nothing is written.
- The helper writes one entry when it finishes, whatever the outcome, including when its status
  record is not its own to write (a newer reset's request stands).
- A helper that cannot be started writes one entry beside its `helper_not_started` record.

The unmatched row comes from two places:
- the terminal check: `orca.ReadWorkerInput` carries it on `InputResult.Unmatched`, a field
  tagged `json:"-"`, so `amalit orca terminal input --json` never prints it;
- the helper's own looks: `TypeResult.Unmatched` is the last line that kept a screen from reading
  idle.

## `reset-context --status`

The shape is unchanged, with two fields added:
- `step`: from the status record; null when none;
- `logFile`: the log's path.

The text form adds one line for each.

## `amalit team host reset-report [--since 7d] [--config <host.yaml>] [--json]`

Read-only, and it sends nothing: no GraphQL, no HTTP and no chat (a test fails on any request).

**Which worktrees it reads.** With `--config`, the worktrees of that host file, as `host
settings-check` reads them. Without it, the worktrees Orca lists on this machine (`orca worktree
list`, a local call). A platform-mode host such as orca1 keeps no local list of its own, and
asking the server would be a network call.

**What it prints:**
- the number of attempts since `--since` (default 7d), and how many came before reset IDs;
- the rate that ended `cleared`;
- counts by outcome, by step and by agent tool and version;
- per worker, its attempts and how many cleared;
- logs that could not be read, as `{worker, code}`.

It prints worker names and codes only: no paths, no session text and no unmatched rows.

**Refusals.** `--since` takes a positive whole number of days, hours or minutes (`7d`, `24h`,
`90m`); anything else exits 2. With no `--config` and no Orca that answers, it exits 10
(`ORCA_UNREACHABLE`) before reading anything. A log that exists and cannot be read is listed with
`LOG_UNREADABLE`; a line that does not parse is counted in `skippedLines`, and the writer drops it
at its next append.

## Tests

- `internal/cmd/team/reset_log_4577_test.go`: an entry for each way the helper ends; a killed call
  has its duration and no exit code; an entry with and without the reset ID; the unmatched row kept
  apart; both files 0600 and bounded (250 appends never pass 200; the newest 20 rows), and the age
  bound on its own (`TestResetLogCutsByAgeAlone4577`, so the count bound cannot hide it); a line
  that does not parse is skipped; `AI_AGENT` parsing that refuses free text.
- `internal/cmd/team_reset_records_4577_test.go`: a refusal with an unknown row is logged at
  `check`, and the row appears in none of stdout, stderr, the error, the log, `--status` (text and
  `--json`) or the report (text, `--json` and stderr); `--status` names the log and the step and
  keeps its old keys; twenty staged resets match the report's counts exactly, with an httptest
  server that fails on any request; bad `--since` values exit 2.
- `internal/cmd/orca/type_at_prompt_4577_test.go`: the typing step names the line that held it
  back; a send reports its exit status; `InputResult.Unmatched` never marshals.

Mutants run against these tests and caught: no count bound, no age bound, an unmatched cap ten times
too large, no `not_recovered` mapping, the row put into the reason, no refusal log, a killed call
given an exit code, `Unmatched` marshalled, and a report that ignores `--since`.

## Hardening (cli#4670)

No change to how a reset behaves; the "no screen text, no path" promise is now enforced where the values enter the
log and the report, not assumed of the probe, Orca or the file.

- **Reader:** `readResetLog` reads with `forEachLogLine` (a `bufio.Reader`, one line held at most `resetLogMaxLine`).
  A longer line, in the middle or last without a line break, counts as one skipped line and is never held whole, so
  it no longer fails the read and stops every later append; the writer drops it at its next append.
- **Codes:** `codeOrUnknown` (`^[A-Za-z0-9][A-Za-z0-9._-]{0,47}$`) is applied once to the probe's refusal reason in
  `clearTerminal` (log and refusal message share it) and to `orcaCode` on the entry and on each call
  (`optionalCode`: absent stays absent). Every `tp.ResetReasons` value and the CLI's own refusal codes pass unchanged.
- **Report:** outcome and step that are not code-shaped, and an agent tool/version failing `resetAgentFrom`'s
  patterns, count as `unknown`; worker names (and those under `unreadable`) are clipped to 256 runes on text and
  `--json` alike, and names equal after clipping add up. The text writer still neutralises control and bidi
  characters with `output.SafeCell` (pinned: removing it from the worker or the unreadable line turns a test red).
- Tests: `reset_log_4670_test.go`, `team_reset_records_refusal_4670_test.go`.
