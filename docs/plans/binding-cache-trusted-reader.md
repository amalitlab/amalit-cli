# One trusted reader for a worker's binding cache (cli#4771, slice A)

Design as built. The reader table, and the gate's ruling on it, are on amalit-cli#4771.

## Why
`team session start` reads its own binding cache through a judgement (#4763, #4765, #4769): a plain directory's `.hadron-team/` is opened without following a link and judged from the descriptors (owner, type, mode), a git-dir file is bounded and never waited on. The host side read the same files by path with its own code and no judgement, and several of those readers **act** on what they read: the deliverer types into a terminal only when the worktree's binding names the recipient; the host poller stops or ends a worktree's processes only when it names the worker and session; a relaunch and `team host move` act as the identity it names; the duplicate-tab sweep closes a worker's extra tabs in the worktrees whose binding names the worker. A planted, loose-mode or foreign-owned file naming a worker would supply the association those gates look for.

## What
- `internal/bindingcache` is the one reader: `Reader.ReadPlain` (descriptor-judged, `O_NOFOLLOW`, `O_NONBLOCK`, bounded), `Reader.ReadGitFile` (a git-dir file: regular, owned by the reader, not group- or world-writable, no link, bounded, non-blocking), `ReadRegular` (the same-user git-dir read of `team`, links followed, #4769), `Reader.CheckPlain` (the first look), and the typed `*Untrusted` error (path, why, and both uids for an owner mismatch). The uid is a field of a `Reader` a package holds unexported: nothing outside a package can change whose cache it trusts.
- Moved behind it: `WorktreeBindingIdentity`, the terminal record, `boundIDs`/`plainBoundIDs` (and their `.git`-pointer read, now bounded and non-blocking), `BindingPath` (the path helper only; it reads nothing), and `BoundAt`. `team`'s own reads are thin wrappers over the same package.
- Every consumer's refusal is named, never "no binding" and never a free worktree: the deliverer holds the send (`binding-mismatch`), the poller's stop/end says "not trusted: <why>", the relaunch and `team host move` refuse with the reason (a target with an untrusted binding is not a free target), the sweep skips the worktree, and `orca status` says a terminal's binding is not trusted instead of "no terminal".
- The #4769 pin lists the callers of the trusted reader too, and what is left as a host-side reader by its own spelling is slice B's: `discoverHostInventory`, `ReadBinding`, `ReadNearestBinding`.

## The owner rule across users
The owner is compared with the **effective** uid. These readers read other workers' caches, but on one host the operator's CLI processes and the workers' terminals run as one user. A host process run as another user (root, a service account) therefore holds with "owned by another user (uid N, read as uid M)" on every consumer above, rather than silently refusing or guessing. No supported deployment is known to do that; if one is, it is its own design issue.

## Not changed
Which identity any command acts as. The terminal record's three checks stay behind the trusted read. Legacy incomplete bindings still read and still prove nothing for a launch.
