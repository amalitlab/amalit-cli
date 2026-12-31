# Reissue a lost worker session credential (cli#4628, slice 1)

Design as built. Server contract: amalit-server#8997 (`reissueSessionCredential`, `resumeSession(credentialLost)`). Spec: `cor:agt:020:03`.

## Surface

- `amalit team session reissue-credential [--session <id>] [--as-person] [--dry-run] [--yes] [--json]`
- `amalit team session start --credential-lost [--as-person]` (the resume form only: no `--as`, no launch grant)

Both are one act with ONE writer, `keepReissued` (`internal/cmd/team/session_reissue_credential.go`).

## Rules, each pinned by a test (`internal/cmd/session_reissue_credential_4628_test.go`)

1. The credential reaches the store file (0600, directory 0700) and no stdout, stderr, log, error text, `--json` or argv, on the success path and on every failure path. A credential that was answered and cannot be kept is a failure (exit 1, "run it again"), never printed as a fallback.
2. It is a person's own act. The request carries the person's login, never a stored session credential and never `AMALIT_SESSION_CREDENTIAL`. A refusal is printed as sent and never retried under another identity.
3. In a directory bound to a worker, or in a process that runs as one, both commands are refused BEFORE anything is sent (exit 2) unless `--as-person` is given. `--yes` does not replace it.
4. `--yes` is required without a terminal (rotation cuts off the old credential). `--dry-run` sends nothing.
5. A lost answer is exit 7 and says the old credential may already be refused; running it again is safe (it rotates again). Nothing is kept.
6. `hold-changed` and `holder-may-not-hold` do not suggest binding again: they point to whoever manages the App.
7. No existing command's exit code changes. `credentialLost` is omitted (never `null`) unless the flag is given.

Slice 2 (`redeem-relaunch`, env-only grant, no bearer) and slice 3 (host `worker.relaunch` handler) are separate PRs.
