# `team task create --dry-run` (cli#3820)

Design as built. Server half: hadron-server#6431 / #6633 (`Query.previewAgentTaskMatch`, spec `cor:agt:060:10`).

- One read, never a mutation. `--dry-run` works with the single-create flags and with `--batch-file` (and `--distinct-assignees`).
- The preview item is the create input's JSON decoded into `PreviewAgentTaskMatchItemInput`, so the two cannot disagree about a field; the preview takes only the match-deciding fields, so title, description and references are not checked.
- Output (`--json` DTO `taskDryRunDTO`): `dryRun: true`, `takenAt`, a `note` saying it is a snapshot, `refusal` (position + reason, only under `--distinct-assignees`), and per task `pick` (name, family, live, needsHostStart), `failureReason`, `candidates` (eligible ones ranked after the pick have no reasons; `TAKEN_IN_BATCH` carries `takenByPosition`).
- `--schedule` and `--instruction` are write-only and exit 2 with `--dry-run`. `TEAM_READ_BUSY` exits 7. A server without the query exits 2 saying nothing was created.
- Reasons "another role" and "no open session" are not printed: they do not exist (Vera's deltas); an unbound worker with no host is `NO_FAMILY`, and a launchable one is a pick that `needsHostStart`.
