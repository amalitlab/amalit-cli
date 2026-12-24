# A relaunched worker binds its own open session (hadron-cli#3785), as built

Governing rule: `cor:agt:020:03` (a fresh context recovers its worker from the server; when that is
ambiguous, the human chooses), with the expected-worker narrowing of hadron-server#3822/#5314
(`resumeSession(input.expectedWorkerRef)`). Spec FIT and gate: the issue's comments. CLI only.

## The failure

A host poller relaunches a worker whose session is still open (C5, #2060) through Orca, in the
worker's worktree, with **no launch grant** and a prompt that says the session is open. After a move
(new host, new worktree) there is no binding file, so `session start` with no `--as` sent no expected
worker, and the server listed every live session on the account (`CHOOSE`, exit 2). A human had to
pick one. The relaunch knew the worker; nothing passed that on.

## What is built

- **Poller (`internal/hostpoller`).** The one Orca launch builder, `orcaProfileLaunchSpec`, takes a
  `launchedFor{WorkerID, Server}`. The relaunch passes the target's worker id and the snapshot's
  server, and the agent's environment gets `HADRON_LAUNCHED_WORKER=<worker id>` and
  `HADRON_LAUNCHED_SERVER=<server>`. `worker.start` passes the zero value and sets neither: its grant
  names the worker. Both variables are scrubbed from any environment the poller passes on, so a
  poller started from a launched agent's shell never hands its own agent's identity to a child.
- **`session start` with no worker named and no grant (`session_resume.go`).**
  - With no binding that carries a worker id, the launched worker is sent as `expectedWorkerRef`,
    but **only when `HADRON_LAUNCHED_SERVER` names the server this command talks to**. Only the
    scheme and host compare case-insensitively, and only literal trailing slashes are ignored; the
    path, query and fragment, an encoded slash (`%2F`) included, must match exactly. Every process
    in the agent's tree inherits the pair, and a QA run against a disposable stack from that shell
    is not this launch, so it gets the plain call.
  - A binding for one worker and a launch for another refuse before any request (exit 2), naming both.
  - A `WORKER_MISMATCH` refusal for a launched worker says the worker came from the launch
    (`launchedMismatchRefusal`), not "this worktree was last bound to", since no binding exists.
  - A person's own shell has neither variable, so a hand start makes the plain call and still lists.

## Why an unverified id is safe here

The variable is a claim only the CLI makes, and the server does not verify it. It doesn't need to:
it only narrows the caller's own resume, judged by the caller's token. A wrong id binds nothing. The
server refuses `WORKER_MISMATCH` before any write, or answers `NOTHING_TO_RESUME`, and it can never
reach another person's session. The launch grant was not used to join an open session, because that
would change a ruled rule (a launch binds a new session; never forced).

## Limits

- The server finds a session that is **live, or holds a resume claim**. One quiet past its liveness
  window with no claim is not found that way. A dormant session cannot be resumed at all
  (`cor:agt:020:13`).
- The server match compares the poller's resolved server URL and the CLI's. A spelling difference
  beyond scheme or host case and a literal trailing slash falls back to the plain call (lists),
  never to a wrong narrowing.
- The `HADRON_LAUNCHED_SERVER` empty check is defensive. It decides nothing while the CLI resolves a
  server, so no test can isolate it.

## Addendum: the launched server also chooses the server (hadron-cli#4405)

When the default server moved, a worker moved to a host with no sign-in to the new default failed
`session start` with "not signed in" before the pair could narrow anything, because nothing read
`AMALIT_LAUNCHED_SERVER` to pick the server. `config.configuredServer` now does, below every
explicit choice. Precedence, highest first: `--server`; `AMALIT_SERVER`; the active context's
server; a server written in `config.toml`; `AMALIT_LAUNCHED_SERVER`; the hosted default. A person's
shell (no variable) is unchanged. The variable names a server and nothing else: not signed in there
is the usual refusal naming that server (exit 3), never a fallback to the default server or another
sign-in, and #3785's rule stands (the launched worker is sent only against the server it names).
Pins: `internal/config/launched_server_4405_test.go`, `internal/cmdutil/launched_server_4405_test.go`,
`internal/cmd/team_resume_launched_server_4405_test.go`.
