# The personal-data access hook (cli#3792), as built

An App can name the paths and tools that hold personal data (hadron-server#6321). Before an agent's tool call runs, a hook checks the call against that list and posts one row for a match. It is a record, never a control: it cannot stop, change or fail the call.

## Where the hook runs

| Harness | Hook point | Matched by path | Installed by |
|---|---|---|---|
| claude, glm, kimi (all run Claude Code) | `PreToolUse` in the worktree's `.claude/settings.local.json` | Read, Edit, Write, MultiEdit, NotebookEdit | the poller at each Orca launch, or `team session install-pii-hook` |
| codex | `PreToolUse` in the Codex home's `hooks.json` | apply_patch (every file the patch names), view_image | a person, with `team session install-pii-hook --tool codex`, then `/hooks` |
| any other | none known | | not covered; `team host status` says so |

Any tool the list names is recorded on all of them, without a path unless it is in the table. **A shell command that reads or writes a listed file is not matched on any harness** (a test pins it). Codex reads most files through its shell, so for Codex this is the larger part.

One shell form is read: a Codex model without the patch tool edits by running `apply_patch <<'EOF'` in the shell, and the hook then gets a `Bash` call (measured with gpt-6.3-astra). The patch's file headers are matched as for the tool itself, indented ones too, because Codex applies them (measured); the row's tool is `Bash`, as Codex reports it. Only the body of `apply_patch`'s own here-document is read, and only when its first line begins a patch and its last line ends it: Codex refuses anything else whole (measured). Several such commands in a row are each read. One that comes after any other command is not, nor one after a patch whose own line holds more (`&& …`, `| …`), because that may have changed the directory. A `cd` is taken to succeed and its argument is read as written, so `~` is not expanded.

Measured on Claude Code 2.1.348 and codex-cli 0.174.0; the captured payloads are the fixtures in `internal/cmd/testdata/pii-hook-3792`.

## Why the poller leaves Codex alone

Codex runs a hook only once a person trusts it, and it holds a new session at a dialog, before the first prompt, while any hook is untrusted. "Continue without trusting" lasts for that one launch. A poller that added the hook would therefore stop every Codex worker on that home. Ruled on the issue: the poller writes nothing there, never writes `trusted_hash` and never bypasses trust. It logs `pii-hook-skipped`, and `team host status` shows `needs-setup`. **Until a person does the setup, Codex workers record nothing.**

Trust covers the command and the timeout together: changing either asks again (measured). Both are pinned by `TestPIIHookCommandTextIsPinned3792`.

## Pieces

- `internal/piihook`: matching, payload parsing, the list cache, the queue. No network and no cobra; the requests are injected.
- `internal/cmd/team/session_pii.go`: `record-pii-access` (the hook) and `install-pii-hook`.
- `internal/hostpoller/piihook.go`: the hook's definition, the poller's step, the state for `host status`. It uses the model-report hook's add-only installer (`installToolHook`). A file that runs the hook for only some tools, more than once, or with any setting other than the installed ones (type, timeout, or one more field) is refused, and `host status` does not count it as installed: adding beside it would record calls twice, another timeout can cut the hook short, and the entry is the user's to change.

The installed line ends in `>/dev/null 2>&1 || exit 0`. Exit 2 from a pre-tool hook denies the call in both tools, and exit 2 is also this CLI's usage error, which an older `hadron` gives for a command it does not know, with a message that the redirection discards.

## Matching

The pattern dialect is the server's, and both repos test the same table (`listPatterns.fixture.json`). A path inside the worktree is matched and recorded relative to its root, however the call wrote it; outside it is absolute. An entry starting with `/` matches only outside paths. Symlinks inside the worktree are not followed.

## Which session

The worktree's binding names the App and session. Codex runs a hook in the directory the session was launched in, also when the command changes directory or has another `workdir` (measured, codex-cli 0.174.0), so its binding is the launched one too. Claude Code runs hooks in the agent's current directory, so the binding is looked up from `CLAUDE_PROJECT_DIR`: an agent that changed into another worker's worktree still records as itself. No binding, or one not known to be made on the current server: nothing is sent, and one log line per session says so. The harness is `HADRON_LAUNCH_FAMILY`, set at launch, or the tool's name.

## When a post fails

| Constant | Value |
|---|---|
| `ListPoll` | the list is read at the session's first call and again once it is 5 minutes old |
| `MissedRowRetryWindow` (`missedRowRetryWindow` in the issue) | 4 hours |
| queue bound | 1000 rows, oldest dropped first |
| backoff | 15 s, doubling to 5 min, or the server's `retryAfterSeconds` |
| one run | 5 s for all its requests and lock waits, 3 s for each request, then at most 2 s to save what was missed; the installed hook's timeout is 10 s |

A row that could not be posted waits in `hadron-pii-queue.json` (0600) beside the binding, and a later tool call sends it, at most 25 per call. After the queue is empty one GAP row follows. Its count is every access that was not posted when it happened, delivered late or lost, with the first and last time. Accesses missed while a GAP row is being sent count for the next one, with their own times. The file is removed when nothing is left. A refusal that cannot succeed later is not queued, only counted. `hadron-pii-access.log` says what failed, by code, never with the path.

## Limits

- Nothing runs between tool calls, so queued rows are sent, or dropped at 4 hours, at the next call. Rows are sent under the session they happened in, and the server refuses a session that has ended. So what a session leaves queued when it ends is not delivered: the worker's next session in that worktree drops it, and its GAP row counts it. Rows of another App, worker or server are dropped and logged, and not counted.
- A request that timed out may have been stored, and the retry then stores it twice. The server has no idempotency key for it.
- While the list cannot be read, the last one read still applies. If none was ever read, calls are not checked, and the log says so.
- If another process holds the queue's lock for those 2 s, the run writes its missed rows to a file of its own (`hadron-pii-missed-*.json`, 0600, no lock needed), and the next run that gets the lock takes them into the queue (cli#4254). A run that dies between saving the queue and removing that file leaves it to be taken in again, so a row can be stored twice. Nothing bounds these files while the lock stays held. A queue that cannot be read or written for another reason still loses the rows, and the log says how many.
- The installed line needs a POSIX shell. It was not tested with Codex on Windows.
- Matching is inside the 5 s: a patch that names thousands of files under a long list may not be checked whole. The log says how many paths were not.
- A pre-tool payload over 64 MiB is not checked; the log says so.
- A queued row arrives with the server's later time. The GAP row says over what period that happened.
- The files belong to the agent's own user, so this records an honest agent's access. It is not protection against one that removes the hook.
