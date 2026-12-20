# Worker sessions from a plain directory

Design-as-built for hadron-cli#1391 (slice S2 of hadron-server#1800, "decouple the agent team from git").

## The problem

The server has held the binding since hadron-server#1956, and a fresh context recovers its worker with a resume claim. Since then, cor:agt:020:03 lets the per-directory binding file be an **optional cache**.

The CLI still needed a git dir to keep that cache. `session start`, a resume and `session shed` therefore failed outside a git checkout with "not inside a git worktree" (exit 2). A non-coding worker had to carry a whole repository checkout just to have somewhere to put one JSON file.

## The ruling

Ruling 0230 (Holger, 2026-11-06) chose **B, a file in the directory**:

- Outside a git checkout the cache lives in the directory itself, under the same lock.
- A directory binds one worker. A second worker's start there is refused, never shared.
- The file's name and place inside the directory are the builder's choice.

## As built

**Where the cache lives** (`internal/cmd/team/state.go`, `locateBinding`):

| context | cache directory |
| --- | --- |
| `HADRON_TEAM_GIT_DIR` set | that directory (unchanged) |
| inside a git checkout | the worktree's git dir (unchanged) |
| git answers "not a git repository (or any of the parent directories)", or there is no git binary | `<cwd>/.hadron-team/` (new) |
| any other git failure | none: the hard `errNoWorktree`, as before |

- `.hadron-team/` holds the same `hadron-team-session.json` and `hadron-team-session.lock` that a git dir holds. The directory is created owner-only (0700), and only by a bind.
- Every bind tightens an existing `.hadron-team/` to 0700, so "owner-only" holds for a directory an earlier version or a person made loose (cli#1969 F8).
- A symlinked `.hadron-team` is refused (it must be a real directory), so the chmod never reaches a shared target (Jibril's BLIND P2 on #2229). The directory is opened without following a symlink, chmodded through that handle, and held as an `os.Root`; the lock and every read, write and removal under the lock go through that root, never the path again, so a swap at any moment redirects nothing. Limit: reads made OUTSIDE the lock (`readBinding`, `whoami`) and the shed cooldown stamp still resolve the path; they change no mode and write nothing a swap could redirect except the cooldown stamp.
- A deleted or unreadable working directory is reported as such (`cannot determine the working directory`), not as "not inside a git worktree" (cli#1969 F3). On macOS `os.Getwd` does not fail for a deleted directory, so the path it returns must still name the directory the process is in (`os.SameFile`), which also catches a directory recreated at the same path (hadron-cli#3860). The cache itself is then created and secured through a handle on the working directory (`"."`), never by that path, so a directory created at the old path after the check cannot receive it (hadron-cli#3876). Limits of that handle (hadron-cli#3898): opening a directory needs read permission on it, so a working directory with write and search only (mode `0300`), where the cache was created by path before #3886, is refused with a message that names the missing read permission; a directory deleted after the last check is the same `cannot determine the working directory ... deleted or moved` refusal; the cache location must be named `.hadron-team` (checked, not only commented); and the raw `openat` that secures it retries `EINTR`, as `os.OpenFile` does.
- **`git init` hides the cache.** A bound plain directory that later becomes a git checkout is a worktree to the CLI, and worktree mode wins: the binding is looked for in the git dir, so `whoami` shows none until the worker starts or resumes again, which creates the worktree's binding. Nothing is lost on the server; a resume recovers the session. This follows ruling 0230 ("inside a git worktree nothing changes") and is stated in the `session start` help (cli#1969 F9).
- The git call is injectable (`team.SetGitDirRunner`), so the plain-directory tests run on every platform rather than through a shell script on PATH (cli#1969 F6).
- Only the **current** directory is consulted, never a parent. A command run in a subdirectory therefore cannot pick up the binding of a directory above it.
- A dubious-ownership refusal, or a corrupt repository, may sit inside a real worktree. That is why only git's own "not a git repository" makes a directory plain: reading a real worktree as plain would put its binding in the wrong place.
- Only the discovery form, "not a git repository (or any of the parent directories)", counts. git says "not a git repository: <path>" for a worktree whose admin dir is gone, or a bad `GIT_DIR`, and that is a real checkout (Rico's §10 P3 on #1968).
- git localizes that message, so the probe runs git under `LC_ALL=C` and `LANGUAGE=C` (Gloria's BLIND F1 on #1968). Without that, a plain directory under a German locale fell into the hard error.

**Readers and writers differ on purpose:**
- A **read** (`readBinding`, `updateBinding`, `clearBinding`, `bindingIsSession`) sees a plain directory's cache only when the binding file already exists. When there is none, it gets `errNoWorktree`, exactly as before.
  - Every existing fallback keys on that error, so none of them changed: `whoami` falls back to the server, signing reads do the same, and the cor:agt:020:03 unbound-write refusal still refuses.
  - Nothing reads or writes a cache that isn't there.
- A **bind** (`writeBinding`, `readBindingForBind`, called by `session start` and the resume) reaches the cache directory, and the lock creates it.

**One worker per plain directory.**
- `session start --as <worker>` refuses **before any session is started or ended** (exit 5) when the directory's binding names a different worker. This includes `--force`, which would otherwise end the other worker's session and then share its directory.
  - The start resolves the named worker, with reads only, and refuses unless its id is the binding's worker id. A binding with no worker id refuses: sameness can't be shown.
  - The cached name is never compared (cli#4039). A rename keeps the worker's id but not its name, so the same worker under its new name starts as under its old one. A name alone would not prove sameness either: it is App-scoped and a slug repeats across Apps (Gizelle's LOCAL F1 on #1968).
  - So a different worker's refusal needs sign-in and a worker lookup first; if either fails, or the name resolves to nothing, that error is the answer. Nothing is written.
- Every "remove <path>" a refusal prints is the absolute cache path, the same spelling `writeBinding`'s refusal uses (cli#1969 F4).
- `writeBinding` re-checks under the lock, against a fresh read, by worker id. A cached binding with no worker id counts as held, since it can't show it is the same worker (Gloria's BLIND F2 on #1968). This backstop covers:
  - a launch grant, whose worker is known only after the bind (start rolls the bind back);
  - a resume (the session stays open, as every failed resume write leaves it);
  - two starts racing in one directory.
- A resume in a directory whose binding names a worker also sends that worker as the expected worker (`expectedWorkerRef` since server 0.48.0, cli#3272), so the server refuses another worker's claim instead of consuming it (cli#1839).
  - A resume over a binding with no worker id has no worker to send, so it refuses (exit 5) before the claim is redeemed.
- Worktrees keep their documented behaviour: a fresh bind replaces whatever binding was there.

**shed.** The cooldown stamp sits beside the binding (`shedStampPath`), in the git dir or in `.hadron-team/`.

## Acceptance → pins

| # | pin |
| --- | --- |
| 1 | `TestPlainDir1391StartBindsAndWhoamiReportsTheWorker` |
| 2 | `TestPlainDir1391ResumeRedeemsAndCaches`, `TestPlainDir1391ShedWritesCheckpointAndClaim` |
| 3 | `TestPlainDir1391UnboundPostRefusesWithNoWrite` (green on main by design: it pins the wall) |
| 4 | the existing session suites, unchanged; `TestPlainDir1391WorktreeStillReplaces` |
| 5 | `TestPlainDir1391SecondWorkerStartIsRefusedBeforeAnyWrite` (with and without `--force`), `TestPlainDir1391SecondWorkerIsRefusedUnderTheLock` (two sequential binds), `TestPlainDir1969ConcurrentBindsLeaveExactlyOneWorker` (the real concurrent pin) |

More pins:
- `TestPlainDir1391ReadsSeeNoCacheAndCreateNothing`: reads stay `errNoWorktree`, and only a bind creates the directory.
- `TestPlainDir1391OtherGitFailuresStayHard`.
- `TestPlainDir1391BindWritesTheCacheUnderTheLockAndReadsBack`: 0700, the same lock file, update and clear.

`TestTeamSessionStartResumeOutsideAWorktreeRefusesFirst` is re-pinned from "no worktree" to "a git failure other than not-a-repository". That case keeps refusing before a claim is spent.

The tests use a `git` shim on `PATH`, so "plain directory" is decided by what git answers, not by where the test's temp dir happens to sit.

## Not done here

- **Issue ask 3:** the lifecycle manager's provisioning procedure gaining a no-checkout mode lives in Hadron role tasks, not this repo. It is routed to the coordinator.
- **Docs:** the hadron-docs pages that say a session needs a git worktree are a companion, filed once this contract lands.
- Host delivery's terminal matching by worktree (`internal/delivery`) is out of scope, as the issue states.
