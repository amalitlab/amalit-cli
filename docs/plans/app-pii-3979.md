# `hadron app pii` (hadron-cli#3979), design as built

The CLI surface for hadron-server#6321's personal-data access record: the list, the
reviewers and the record. The hook that writes the record is `team session
record-pii-access` (cli#3792, docs/plans/pii-access-hook-3792.md). The governing rule is the
drafted pii-access-record spec (the corpus has no citation for it yet, Holger 2026-11-18); the
gate is the CHECKED comment on the issue, with Petra's two "Deltas met" comments (the later
one replaces the first one's delta 4).

## Commands

| Command | Operation | Session |
|---|---|---|
| `app pii list <app>` | `appPiiAccessList` (the query cli#3792 added) | none: open to workers |
| `app pii set <app> --file <path>\|-` | `setAppPiiAccessList` | bound worker session sent |
| `app pii reviewers list <app>` | `appSecurityReviewers` | bound worker session sent |
| `app pii reviewers set <app> (--user <ref>... \| --none)` | `setAppSecurityReviewers` | bound worker session sent |
| `app pii record <app> [--limit N] [--after <cursor>]` | `piiAccessRecords` | bound worker session sent |

`--json` shapes are explicit DTOs (`piiListDTO`, `piiReviewersDTO`, `piiRecordPageDTO`) with
the server's field names; empty lists render `[]`, absent values `null`.

## The session rule

Managing the list, naming the reviewers and reading the record are a person's own acts, never
a worker's. The server recognises a worker only by the session a request carries, and a worker
running the CLI on its holder's login is otherwise the holder. So the four commands above send the
bound worktree's session through `cmdutil.PersonOnlyWriteSession` (the Agent-management writes'
resolver, moved from `agent.personWriteSession`, which now delegates) and the server refuses. A binding
that cannot be read, is incomplete or names another server stops the command before any request;
outside a bound worktree nothing is sent. The refusal is `APP_NOT_FOUND` (as for a missing App), so when
the request carried a session the CLI adds a line that these are a person's own acts, to be run outside the
worker's worktree. One request; never retried without the session.

## Pins in words

`set` and `reviewers set` print before writing that they replace the whole list or set and that the last
save wins (no expected revision); `set` adds that a list can be shortened but never emptied. The four refusal
codes are each explained in words with the server's text kept. `record` pages with `hasMore`/`endCursor`, names
the next `--after` on stderr and says a page is not a complete audit. Eligibility of a reviewer and every limit on the
list are the server's: no client rule, so hadron-server#6737 arrives as a refusal the client already shows.

## Out of scope

A deleted App's record had no discovery when this shipped; see "Deleted Apps" below. Schema snapshot: unchanged by this change; the
fields came with cli#3792's refresh (server 4f2443003a).

## Deleted Apps (cli#4082, server#6837)

`app pii deleted [--limit N] [--after <cursor>]` wraps `deletedAppsWithPiiAccessRecord` so that
`record <appId>` has an ID to take. `--json` is `{items: [{appId, name, deletedAt}], hasMore, endCursor}`,
the three fields QNR A allows and nothing else of a deleted App. Session rule as `record`
(`PersonOnlyWriteSession`); the command names no App, so the added line says the list is for a person
acting as themselves. An empty page reads "no deleted App whose record you may read", because the server
answers an empty page, not a refusal, to anyone else. A server without the query is refused as too old.
