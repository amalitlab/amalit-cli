# `coding pr freeze --when-green` (cli#4448), as built

## Why
Builders kept ending a turn on "once CI is green I'll freeze", and nothing wakes them when it is
(finding `hrn:node:hadronmemory.com:dev:findings:builders-idle-after-ci-green`). `--when-green` turns
the wait and the freeze into one blocking command, so the builder's last action in a turn is the wait
itself. Holger allowed a CLI that acts on CI state with a CLI-side wait (QAAY, answer A, 2026-12-24).
The platform stays unaware of GitHub (the 2026-11-23 line): no server change, no wake, no webhook.

## How CI is read
- **Through the caller's own GitHub CLI.** `gh pr view <PR URL> --json headRefOid,state,statusCheckRollup`
  returns the PR's head and that head's checks in one answer, so head and checks always come from the
  same snapshot.
- **No GitHub credential in the CLI.** gh uses its own sign-in (`gh auth login`, or `GH_TOKEN` in the
  caller's environment). amalit never reads, stores or sends that credential. gh is started with the
  caller's environment minus every `AMALIT_*` and `HADRON_*` variable, so the amalit token, launch
  grants and host keys never reach it, and with `GH_PROMPT_DISABLED=1` and `GH_NO_UPDATE_NOTIFIER=1`.
- **The PR URL must have the shape** `https://<host>/<owner>/<repo>/pull/<n>`, with no port. It is passed
  to gh as an argument (exec, no shell), and the anchored shape also keeps it from being read as a gh flag.
- **Only github.com, or the caller's own `GH_HOST`, is contacted** (SECURITY F1 on #4456). The URL
  usually comes from the build task's reference, which anyone who may update the task can set. gh
  attaches `GH_ENTERPRISE_TOKEN` / `GITHUB_ENTERPRISE_TOKEN` to requests for any host other than
  github.com. So any other host is refused (exit 2, the value not echoed, gh not run), and those two
  variables are given to gh only for a PR on the caller's `GH_HOST`.
- **One gh read is capped at 60 seconds.** Its failure message is gh's first stderr line, made safe for
  a terminal and cut at 200 characters.

## What counts as green
- **Every check reported at the head counts, not only required ones.** amalit-cli has no required checks
  configured, so a "required only" rule would freeze with nothing checked. Counting every check matches
  drive-my-pr's "CI on that exact head is green".
- **The newest run of a check wins**, by `startedAt`, keyed by kind, workflow and name. A re-run that
  passed clears an earlier failure. A run with no start time yet (empty, or the zero time) is a queued
  re-run and counts as the newest, so it is never hidden behind an older success.
- **A check run** passes on SUCCESS, NEUTRAL or SKIPPED. It is pending until it is COMPLETED with a
  conclusion, and fails on any other conclusion, including one this CLI does not know.
- **A commit status** passes on SUCCESS, is pending on PENDING or EXPECTED, and fails otherwise.
- **Green must hold on two reads in a row**, 30 seconds apart. A workflow that registers its checks
  shortly after another finished is not missed. No checks at all is never green.

## Flow
1. Find the PR from the build task's pull-request reference, or from `--pr`. With `--pr` and no PR
   reference on the task, the reference is added; a `--pr` that differs from the task's reference is
   refused. This uses a narrow `PRTaskReferences` read.
2. Read the PR with gh. A head given on the command line must be the PR's head. The PR must be OPEN.
3. Only then, with `--pr` and no reference, append it (`PRTaskSetReferences`). The server's input
   replaces the whole list, so the list just read is sent back with the new item at the end; the answer
   must list the new reference.
4. Poll until green, a failure, a moved head, a closed PR, the timeout or an interrupt.
5. Freeze the head that was watched with the existing `PRFreeze` mutation.

## Exits (nothing is frozen on any of them)
| Exit | When |
|---|---|
| 1 | A check failed (each failed check named) |
| 5 | The head moved (both named), the PR is not OPEN, or a given head is not the PR's head |
| 6 | Timeout (default 45m, at most 24h) with checks pending (named) or none reported; or interrupted |
| 7 | gh could not read the PR, on the first read or on three reads in a row |
| 2 | Bad flags, no PR reference and no `--pr`, a malformed or conflicting `--pr`, gh not on PATH |

## Limits
- **A push after the last read** and before the freeze mutation still freezes the head that was watched
  and found green. Its seats then review that head, and the new head needs its own freeze, as after any
  push.
- **The `--pr` append is read-modify-write.** A reference added to the task by someone else between the
  read and the write is lost. The window is one request long.
- **gh must be installed and signed in** on the machine that runs the wait.
