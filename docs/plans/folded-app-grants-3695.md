# Folded App grants through `Grant` (cli#3695), as built

> **Partly superseded by amalit-cli#4420 and #4421:** `grant rm` of `WORKERS_STAFF`
> or `APP_MEMBERS` no longer revokes a pre-fold `AppGrant` row (the "pre-fold
> row" in the command table and step 4 of the `rm` flow below). The `--json`
> `appGrant` key stays but is always `null`. The `Grant` side of this plan, and
> the `TICKER_SUBSCRIBE_WORKERS` route, still describe the command.

Companion of hadron-server#6159 (server slice: PR #6241). The named App grants
`WORKERS_STAFF` and `APP_MEMBERS` moved to signed `Grant`s of the actions
`workers.staff` and `app.members` (cor:agt:080:24, cor:acl:140:02). Either a
worker or an Agent installed in the App may hold one. Since #6241 an `AppGrant`
of either name allows nothing, and the server will drop both names from
`AppGrantName` once the CLI, portal and docs have moved. `TICKER_SUBSCRIBE_WORKERS`
stays an `AppGrant` (Q3).

## Command shape

No new command: `hadron team grant add|rm <holder-ref> <name>` route by name.

| name | add | rm |
|---|---|---|
| `TICKER_SUBSCRIBE_WORKERS` | `grantApp`, as before | `revokeAppGrant`, as before |
| `WORKERS_STAFF`, `APP_MEMBERS` | `createGrant` (pending) | `appGrants` scan + `revokeGrant` each, then `revokeAppGrant` for a worker's pre-fold row |

New flags on both verbs: `--holder worker|agent` (default `worker`); on `add`,
`--reason <text>`. They are refused (exit 2, before any request) where they
don't apply: `--holder agent` and `--reason` with `TICKER_SUBSCRIBE_WORKERS`.
For a folded name, `--reason` is required, because `CreateGrantInput.reason`
is required and is shown to the signer. This is how the holder rule splits
(the issue's D3): the ticker name is held only by a worker, the folded names by
a worker or an Agent.

## add, folded name

- The holder ref is resolved to an id (`createGrant` takes an id, never a URN):
  a worker through `resolveWorkerID` (id, URN or name in the App), an Agent
  through `agent(ref:) { id }` (new operation `TeamGrantHolderAgent`).
- `createGrant(input: {action, values: {}, holderKind, holderRef, reason, appRef})`:
  the person arm, naming the App. `createGrant` isn't an authored write, so no
  worker session goes with it. Giving stays person-only, as `add` always was
  (cor:dmo:050:12). The actions declare no parameters, hence `values: {}`.
- The grant is born pending and allows nothing until a person signs it
  (cor:acl:140:04, :07). The CLI neither signs nor asks for a signature. The
  stderr line names `team grant request-signature <id>`.
- `grantApp` is never sent for these names (acceptance 4), so the command keeps
  working when the enum drops them, and no unsigned grant is made (acceptance 1).
- Output is the manager grant shape `team grant create` already prints.

## rm, folded name

1. Resolve the holder id as above.
2. Page `appGrants(appRef)` to exhaustion (page 200; issue #23). Keep the
   holder's grants of the action that are PENDING or ACTIVE. The server's
   `endGrant` leaves REVOKED, WITHDRAWN, HOLDER_GONE, EXPIRED and SPENT grants
   as they are, and none of them allows anything. The read goes as the person: a worker
   session reads an empty page.
3. `revokeGrant` each one, with `--instruction`'s claim on the instructed path.
   A grant counts as revoked only if it comes back REVOKED. One that comes back
   in another end state ended between the read and the call: it is not counted,
   and a stderr note names it and its state. One that comes back PENDING or
   ACTIVE means the revoke did not take (cor:acl:140:05): rm fails, exit 1,
   after naming what it already revoked (cli#4116 items 12 and 14).
4. For a worker holder only, revoke a pre-fold row (D2) with `revokeAppGrant`,
   through an operation whose document names the value as a **literal**
   (`TeamPreFoldGrantRm{WorkersStaff,AppMembers}[Instructed]`), never as a
   `$name` variable. Two answers, and only when every error in the envelope is
   one of them, mean there is no such row: `APP_GRANT_NOT_FOUND` at the
   `revokeAppGrant` field (no live row), and a static validation refusal naming
   the value (the server's `AppGrantName` no longer has it). As a variable, the
   dropped value would come back as the server's concealed `BAD_USER_INPUT`
   ("Invalid GraphQL variable input."), which also covers unrelated input, so
   it is never read as the dropped name
   (`findings:new-enum-variable-coercion-hides-schema-skew`). Any other answer
   fails the command, and stderr names any grant revoked before it. A test in
   `internal/api` validates the generated documents against the snapshot and
   against the snapshot with the value removed.
5. Nothing revoked at all → exit 4.

`--json`: `{grants: [<manager grant>...], appGrant: <AppGrant receipt> | null}`.
The pre-fold row is printed as the `AppGrant` it is, never as a `Grant`.

## Contract changes

- `--json` of `add`/`rm` for the two folded names changes shape: it was the
  `AppGrant` receipt and is now the `Grant` (add) or the revoke summary (rm).
  The `AppGrant` receipt stays for `TICKER_SUBSCRIBE_WORKERS`. Existing pins that
  exercised the `grantApp`/`revokeAppGrant` path through a folded name
  (#1336, #2448) now use `TICKER_SUBSCRIBE_WORKERS`, which is still that path.
- The interactive rm prompt names the holder kind ("from worker …" / "from agent …").

## Not done here

- ~~There is no server read that lists `AppGrant` rows.~~ Done in cli#4119: the
  server read exists (`appWorkerGrants`, hadron-server#7219 / #7257) and
  `amalit team grant app-worker-list <app>` lists the App's named App grant rows,
  pre-fold WORKERS_STAFF and APP_MEMBERS included, as App grant records (never as
  signed Grants, never as active or allowing: only `revokedAt` tells live from
  revoked). An empty page says "none are visible to you", since only a person who
  manages the App gets rows. The command is transitional: hadron-server#6159
  retires the record and the read, and a server without it is answered with one
  sentence naming #6159 and no trace. Acceptance 3's "stays listed" is delivered.
- The signing ceremony and the production re-sign step (cor:agt:080:24 "Sign
  again") stay out of scope.
