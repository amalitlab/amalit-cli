# Keying a Worker by id, not URN text (cli#4554)

Epic #6382 W10 (amalit-server#8884): a rename reissues a Worker's URN, the old text stops resolving, and a freed slug may name another Worker. The id never changes. This records, as built, every place the CLI stores, caches, compares or builds a link from a Worker URN as text, and what each does after a rename.

## Rule

Compare ids, never URN text. A stored URN that no longer resolves says so, points at the id, and never re-finds the Worker by name or slug (a slug that now names another Worker would be taken as the same one).

## Audit

| Place | Outcome | Pinned by |
|---|---|---|
| Session binding file (`workerId`; `workerName` is a display label) | already keyed by id | `TestPlainDir4039RenamedWorkerStartsUnderItsNewName` |
| `session start --as <ref>` in a bound plain directory | already keyed by id: the resolved Worker's id is compared with the cached one | `TestPlainDir4039*`, `TestPlainDir1391SameNameWorkerOfAnotherAppIsRefusedBeforeAnyMutation` (a slug or URN that now names another Worker) |
| Delivery, host-move, filter-report and launch bindings | already keyed by id (`WorkerID`) | the packages' binding tests |
| Host poller agents and `workerRefs` (platform config built from assignments by `WorkerID`) | already keyed by id | `TestRefForAfterARename4554` (an id reaches a renamed Worker; an old URN or name never attaches one) |
| Router roster (`RosterEntry.Worker`) | already keyed by id; `name` is a label | `internal/teamrouter` config tests |
| Terminal titles (`healthTitles`) | already keyed by id, matched through the worktree's binding | `TestHealthTitles*` |
| `workerUrn` fields in `org signing` and `host workers` | display-only, printed as served | n/a |
| `chat.identity` in `.amalit/config.json` | a label, not a Worker reference | n/a |
| Worker lookup by URN (`lookupWorker`, manager-controls direct read) | **changed**: a URN that names nothing says the Worker may have been renamed and points at the id, keeping the server code | `TestWorkerGetOldURNSaysRenamed4554`, `TestStaleWorkerURNEveryDirectReadSaysRenamed4554`, `TestStaleWorkerURNKeepsTheServerCode4554` |
| Host log for a refused URN-spelled ref | **changed**: the same hint, never for a name or an id | `TestRefusedWorkerURNLogSaysRenamed4554` |
| `team worker` and `team worker rename` help | **changed**: no longer promise a stable URN | `TestWorkerHelpDoesNotPromiseAStableURN4554` |
| Host file `workers:` keys and `State.Created` (ref text a person writes) | not changed: needs the server to answer with the id of a refused ref | follow-up #4564 |
| Host poller `refFor` (matches by the Worker's current id, URN or name) | not changed: an old name or URN leaves a registered Worker unmatched | follow-up #4565 |

## Why the hint is not gated on a refusal code

`HOST_WORKER_NOT_ASSIGNED` is the only registration refusal code and the schema documents it as "whatever the reason", so it cannot tell a rename from the other causes. The hint is one conditional cause on a line that already carries the code, and only for a ref spelled as a worker URN.
