# `team task create --dry-run` (cli#3820)

Design as built. Server half: hadron-server#6431 (the issue) and #6633 (the merge) (`Query.previewAgentTaskMatch`, spec `cor:agt:060:10`).

- One read, never a mutation. `--dry-run` works with the single-create flags and with `--batch-file` (and `--distinct-assignees`).
- The preview item is the create input's JSON decoded into `PreviewAgentTaskMatchItemInput`, so the two cannot disagree about a field; the preview takes only the match-deciding fields, so title, description and references are not checked.
- Output (`--json` DTO `taskDryRunDTO`): `dryRun: true`, `takenAt`, a `note` saying it is a snapshot, `refusal` (position + reason, only under `--distinct-assignees`), and per task `pick` (name, family, live, needsHostStart), `failureReason`, `candidates` (eligible ones ranked after the pick have no reasons; `TAKEN_IN_BATCH` carries `takenByPosition`).
- `--schedule` and `--instruction` are write-only and exit 2 with `--dry-run`. `TEAM_READ_BUSY` exits 7. A server without the query exits 2 saying nothing was created.
- Reasons "another role" and "no open session" are not printed: they do not exist (the spec review's deltas on the issue); an unbound worker with no host is `NO_FAMILY`, and a launchable one is a pick that `needsHostStart`.
- Whether the create would match at all: the preview has no `match` field, so each item carries `matchRequested` (the task's `match: true`); when false the text says a real create leaves the task unassigned for the automatic match, and the pick is who that match would pick.
- Exit status: 0 whatever the answer; `pick` is null in `--json` when nobody would match. Text glosses each skip reason in the schema's enum and each documented failure reason (a test pins both); `--json` keeps the bare code.
- Flags that do not decide the match (`--start-by`, `--tag`, ...) are named on stderr as ignored; a test requires every `task create` flag to be classified.
- Known limit: the preview is a query, so it carries no worker session, and a bound worker's child-task preview (`parentTaskRef`) is refused `TASK_NOT_ASSIGNEE` though the create is not. Open: cli#4310.
