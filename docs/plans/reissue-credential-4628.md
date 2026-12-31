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

## Slice 2: `team session redeem-relaunch`

The agent a host relaunches redeems the relaunch grant for its session's new credential (`redeemRelaunchGrant`).

- The grant is read from `AMALIT_RELAUNCH_GRANT` only (its own variable, added to the host's scrub list and to `AgentEnvMarks`), beside `AMALIT_HOST_ID` and `AMALIT_SESSION_ID`. There is no flag, so it is never on an argument list; the variable is unset in the process once read.
- The client is built without a token and never reads `AMALIT_SESSION_CREDENTIAL`; a plain-http server is refused before sending.
- A grant is never resent: one request after a lost answer, exit 7, "may be spent".
- Credentials off (`LAUNCH_REDEEM_UNAVAILABLE`): exit 7, nothing redeemed, the grant unspent, no promise the session continues.
- `hold-changed` / `holder-may-not-hold` point to whoever manages the App, never to binding again.
- The credential is kept by the same writer as slice 1 (`keepReissued`).
- The command unsets the grant only in its own process. Clearing it for the rest of the agent's session is the host's hand-over (slice 3); until then the grant is single-use, so it is spent after the redeem.
- The grant is the launched server's: when `AMALIT_LAUNCHED_SERVER` is set and the selected server differs, the command refuses with exit 2 and sends nothing.
- A credential answered but not kept after a redeem says the grant is spent and names the person's `reissue-credential --as-person`; it never says to run the redeem again.
