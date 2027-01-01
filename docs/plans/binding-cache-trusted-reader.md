# One trusted reader for a worker's binding cache (cli#4771, slice A)

Design as built. The reader table, and the gate's ruling on it, are on amalit-cli#4771.

## Why
`team session start` reads its own binding cache through a judgement (#4763, #4765, #4769): a plain directory's `.hadron-team/` is opened without following a link and judged from the descriptors (owner, type, mode), a git-dir file is bounded and never waited on. The host side read the same files by path with its own code and no judgement, and several of those readers **act** on what they read: the deliverer types into a terminal only when the worktree's binding names the recipient; the host poller stops or ends a worktree's processes only when it names the worker and session; a relaunch and `team host move` act as the identity it names; the duplicate-tab sweep closes a worker's extra tabs in the worktrees whose binding names the worker. A planted, loose-mode or foreign-owned file naming a worker would supply the association those gates look for.

## What
- `internal/bindingcache` is the one reader: `Reader.ReadPlain` (descriptor-judged, `O_NOFOLLOW`, `O_NONBLOCK`, bounded), `Reader.ReadGitFile` (a git-dir file: regular, owned by the reader, not group- or world-writable, no link, bounded, non-blocking), `ReadRegular` (the same-user git-dir read of `team`, links followed, #4769), `Reader.CheckPlain` (the first look), and the typed `*Untrusted` error (path, why, and both uids for an owner mismatch). The uid is a field of a `Reader` a package holds unexported: nothing outside a package can change whose cache it trusts.
- Moved behind it: `WorktreeBindingIdentity`, the terminal record, `boundIDs`/`plainBoundIDs` (and their `.git`-pointer read, now bounded and non-blocking), `BindingPath` (the path helper only; it reads nothing), and `BoundAt`. `team`'s own reads are thin wrappers over the same package.
- Every consumer's refusal is named, never "no binding" and never a free worktree: the deliverer holds the send (`binding-mismatch`), the poller's stop/end says "not trusted: <why>", the relaunch and `team host move` refuse with the reason (a target with an untrusted binding is not a free target), the sweep skips the worktree, and `orca status` says a terminal's binding is not trusted instead of "no terminal".
- The #4769 pin lists the callers of the trusted reader too.

## Slice B: the labelling readers
`discoverHostInventory` (the host plan), `filterreport.ReadBinding` and `ReadNearestBinding` (the filter report and `worker find --filtered`'s ambient App) read through the same reader; nothing reads a binding by its own spelling any more (`TestTrustedReadersDoNotReadByPath4771` fails on an `os.ReadFile`/`os.Open`/`readHostFile` put back in any of them, and the #4769 pin's allow-list holds only true readers). A planted file is named: the host plan says a worktree's session binding is not trusted, with the reason, instead of the generic git-inventory failure; the filter report's fixed, path-free code is `binding_not_trusted` (never `binding_unreadable`, never another worker's binding); `worker find --filtered` says the binding is not trusted instead of "no team App". Old incomplete bindings still read (`ReadBinding` needs only a worker id) and prove nothing for a launch, as before.

`ReadNearestBinding` reads a plain directory's cache only where the walk starts. A `.hadron-team` in an enclosing directory is still a boundary (the walk never falls through to an outer worker) but is not read: a cache planted in a parent is no worker's ambient binding. This reverses what `TestAmbientBindingStopsAtFirstBoundary953` asserted (an outer plain cache read from a subdirectory); the ruling on #4771 is the reason, and the test now asserts a git-dir binding is inherited and a parent's plain cache is not.

## The owner rule across users
The owner is compared with the **effective** uid. These readers read other workers' caches, but on one host the operator's CLI processes and the workers' terminals run as one user. A host process run as another user (root, a service account) therefore holds with "owned by another user (uid N, read as uid M)" on every consumer above, rather than silently refusing or guessing. No supported deployment is known to do that; if one is, it is its own design issue.

## Not changed
Which identity any command acts as. The terminal record's three checks stay behind the trusted read. Legacy incomplete bindings still read and still prove nothing for a launch.
