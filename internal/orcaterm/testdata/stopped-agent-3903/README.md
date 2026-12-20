# The tab a stopped agent leaves behind (cli#3903)

`orca terminal read --screen --json` from scratch terminals in a throwaway
worktree with no worker bound: Claude Code 2.1.347 and Codex CLI 0.174.0, each
after one finished turn, stopped by `team host move`'s own stop
(`hostpoller.ExecHost.StopAgents`). Each was typed into the terminal's shell.
Verbatim except `_meta` dropped, `id` set to `scratch`, the handle and session
ids zeroed, the shell prompt's user@hostname replaced by `user@host`, and the
launcher's name replaced by `claude`. In every one Orca named no agent any more
(`agentIdentity` null) and the terminal was connected and writable.

| file | how it ended | status reads |
|---|---|---|
| `codex-terminated` | SIGTERM | `dark/bare_shell` |
| `claude-terminated` | SIGTERM, `tui: fullscreen` | `dark/bare_shell` |
| `claude-inline-terminated` | SIGTERM, `tui: default` (draws inline, no alternate screen) | `locked/unrecognized` |
| `codex-killed`, `claude-killed` | SIGKILL after SIGTERM went unanswered for 5s | `locked/unrecognized` |

For the two `-killed` files the process was frozen first (SIGSTOP), so that it
could not answer SIGTERM; the `Stopped` line on the screen comes from that.

An agent the host poller launched leaves no tab: the poller's command `exec`s
the agent in place of the terminal's shell, so the terminal goes with it. Seen
for Codex and Claude on SIGTERM and for Codex on SIGKILL.
