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
the delivery and push reasons. The server does not have `plan_mode` yet, so the
roster still shows `unrecognized` for these workers. `orca terminal input` and
`context reset` are unchanged.
