# Claude Code's plan mode is named

A Claude Code session in plan mode was held as an unknown screen. It is still
held, on purpose, and now says why:

- `orca terminal status` reports `locked` with reason `plan_mode` (a running
  turn there reads `busy`).
- `team host run` holds wakes and chat with the reason `plan-mode`, and types,
  submits and clears nothing. They are delivered once plan mode ends.
- `team push` holds with reason `plan-mode` and sends no key. It used to clear a
  draft in such a box and then send nothing.

`plan_mode` is a new value of `terminal-status@1`'s `reason` (a consumer that
matched `unrecognized` for this case now sees it), and `plan-mode` of
the delivery and push reasons. The roster showed `unrecognized` for these workers
until cli#4556: `team health sweep` now sends `plan_mode` itself, so it needs a
server that has the value (amalit-server `efd7d93236`, the commit; version 0.191.0
contains it). A server from before that commit refuses the whole
sweep's report at validation, not only the plan-mode worker's row, and nothing is
stored until the server is upgraded. `orca terminal input` and `context reset` are
unchanged.
