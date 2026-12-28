# Worker session credential in the CLI (cli#4537, design as built)

CLI slice of amalit-server#1880 (server: #8996 redeem, #8997 re-issue, `Session.credential`). A worker's bind returns a
credential scoped to that one session; the CLI keeps it, sends it for the session's commands, hands it to a relaunched
agent, and never shows it.

## What was built

| Item | Where |
| --- | --- |
| Keep (item 1) | `internal/sessioncred` (store, `Secret`), `team/session_credential.go`, called after the binding is written by `session start` and the resume path |
| Use (item 2) | `cmdutil/sessioncred.go` (`bearerFor`), `Factory.graphQLClient`; refusal hint in `cmd/root.go` |
| Hand over (item 3) | `hostpoller/orcalaunch.go` (`launchedFor.HostID/SessionID`, `loadSessionCredential`), `scrubbedEnv` in `hostpoller/host.go` |
| Redeem (item 4) | `team/launch_redeem.go`, `RedeemLaunchGrant` in `queries/team.graphql` |
| Refusals shown plainly (item 6) | `withSessionCredentialHint`; no fallback on the person's token after a refusal |
| Re-issue (item 5) | not here (server S6/#8997) |
| Host permissions (scope 5) | amalit-cli#4588 |

## The selector (named, as the issue requires)

A command sends the credential of exactly one session, chosen from two *hand-bound* selectors, never from the directory
alone:

1. the environment: `AMALIT_SESSION_ID` with `AMALIT_SESSION_CREDENTIAL` (set by the host that launched or relaunched the
   agent; they come together or the command is refused), and
2. the worktree binding's session (written by `session start`).

Both are cross-checked against the stored record (session, worker, App, server). **The environment pair counts only when a
kept record exists for it on this server**: the record is what binds a credential to its server (an environment pair alone
would go to whatever `--server` says, e.g. a prompt-injected `amalit --server <elsewhere>`) and to its worker. With no such
record the environment names nothing, and the worktree binding (or the holder's token) decides. Consequence, stated: after a
reset in the same process the old session's record is gone, so the stale environment pair is ignored and the worktree's newer
binding is used; and a process of worker A whose own record is absent on this host, run in worker B's worktree, reads as B's
(S3 is enforced whenever A's record exists, which it does for any session this host handed over and has not ended; a bind that replaces ANOTHER worker's binding keeps that record, and only a same-worker reset drops the old one). Rules (`sessioncred.Select`):
`--as-me` wins; a binding for another server is ignored; two candidates for the same worker/App with different sessions
(a reset in the same process) take the worktree's newer binding; two different workers/Apps are refused (exit 2,
nothing sent) — test S3; a record that disagrees with its binding is refused; an unreadable record is an error, never a
quiet fallback.

Decisions reviewers should rule on:

- **AMALIT_TOKEN does not outrank the credential.** An agent shell commonly has it exported; a credential that gave way
  to it would never be sent. `--as-me` is the person's way out. A live impersonation does outrank the credential.
- **A bind runs as the person.** `session start` sets `--as-me` itself: it is the act that issues the credential and
  must not run on the one it replaces. The redeem sends no bearer at all.
- **Per-process authored-write attribution** (`AuthoredWriteContext`, the `X-Session` style header) is not attached to a
  client that sends the credential: the credential *is* its session.

## Release condition

Use only a credential whose bind answered `credentialAccepted: true`. A record that was not accepted is kept but unused:
commands run on the holder's token and one `note:` says to bind again (said once per session: the record carries a
`notedNotAccepted` mark). Switch off → commands behave as today.

## Never shown

(Printing is what is prevented. `AMALIT_SESSION_CREDENTIAL` is in the agent's process environment, which the model's own
shell can read with `env`, the same as the launch grant is today; "never shown" means never printed, logged or put in an
argument by this CLI.)

`sessioncred.Secret` renders `[session credential]` under every fmt verb, JSON and text marshalling; the only
extraction is `Reveal()`, called by the store writer and the transport. The record file is 0600 in a 0700 directory,
opened without following symlinks, size-capped and re-checked on load (owner-only bits, regular file, matches its own
session/server name). Tests assert the credential and the grant are in no stdout (text and `--json`), stderr, error or
worktree file, for the bind, the use and every redeem outcome.

## Redeem (build conditions from the FIT on #4588)

1. Tokenless client (`api.NewClient(server, "")`), not `PublicGraphQLClient` (which attaches a stored token).
2. `RequireSecureURL(server, grant)`: the grant never rides over plain http to a non-loopback server.
3. The host passes `AMALIT_HOST_ID` (its registered id) beside the grant; invalid → exit 2, never guessed from the
   machine name; absent → the start goes as it did (holder's token).
4. Fall back to the holder's token only on `LAUNCH_REDEEM_UNAVAILABLE` or an unknown operation, with a stderr line; any
   other refusal fails the start.
5. A lost answer is exit 7, "outcome unknown", no second request and no fallback.
6. The grant is read from the environment; nothing here prints it.

## Hand-over

`AMALIT_HOST_ID`, `AMALIT_SESSION_ID`, `AMALIT_SESSION_CREDENTIAL` are in `scrubbedEnv`, so a host's own copy never
reaches an agent it did not mean to give it to. A relaunch under an open session adds the session's *accepted* credential
to the 0600 launch env file (the same channel the grant already uses). Real relaunch and a reset in the same process both
recover: the first through the environment, the second through the newer worktree binding.

## Server compatibility

`startSession` and `resumeSession` select `credential`/`credentialAccepted`. A server older than the schema that added them
(amalit-server 3c33dc02) rejects the document at validation, before anything runs. Per Peter's ruling on BLIND F2, the CLI
sends the same request once more without those two fields, only when every error is the GRAPHQL_VALIDATION_FAILED rejection of
`credential` (and `credentialAccepted`) and not a 5xx; any other refusal is returned as it came. The retry is not a second
write (nothing ran), and the bind it makes is the not-accepted case: no credential comes back or is kept, the session runs on
the holder's token as before, and one stderr line says so. Redeem alone is judged by the same anchored predicate on
`redeemLaunchGrant` (plus its input type and the new session fields).

`--as-person` (team host issue/consent, worker onboard) counts as `--as-me`: the holder's token, never the worker's credential.

## Kept records

A record is removed by `session end` on this host, by a same-worker reset, and by `Store.Prune` (60 days by modification time, run at each bind that keeps a credential; the selector touches a record each time it is used, so a session in use never ages out)
for sessions that ended elsewhere or whose process died after another worker's bind replaced its binding. A record is looked
up by session id and server, never through the worktree binding. Residual: a bound session idle for 60 days loses its record, and its commands then run on the holder's token as a session with no credential does (the CLI cannot tell the two apart: the binding does not record that a credential was kept).

A session ended by the server, the host or another machine leaves its 0600 file until the prune; the server refuses an ended
session's credential, so the file is inert. The hand-over to a relaunched agent also requires the record's worker to be the
relaunch's worker.

## Out of scope / follow-ups

- A launched agent with no stored login at all (the post-redeem reads still use the holder's token when one exists).
- Re-issue of a lost credential (server #8997).
