# `--waiting-task-weight` and `team worker load`

`hadron agent create` and `hadron agent update` take `--waiting-task-weight`:
how much a task of the Agent's workers counts toward its open-task limit while
it only waits on an open child task. `hadron agent get` shows it, and the new
`hadron team worker load <worker>` prints one worker's open-task load as the
matcher reads it. Both need server 2026-12-15 or later.

- The number goes to the server as typed. The CLI checks no range and rounds
  nothing; the server accepts 0.1 to 1 with at most two decimals and refuses
  the rest with `BAD_USER_INPUT` (exit 2). `NaN` and the infinities are a usage
  error.
- With `--open-task-limit` the weight goes in the same write, so a refused
  weight leaves the limit unchanged. A write without the flag is unchanged and
  works on an older server.
- On a server without the weight the write is refused (exit 2, nothing changed),
  and `agent get` shows `waiting task weight: unknown (server before
  2026-12-15)`.
- `team worker load` prints `hasRoom` as "room". It is the matcher's room test
  and does not promise a match: the worker also has to be available. It says
  when the worker holds a task that ends its session. The limit and the weight
  are those of the Agent the worker's open session is bound under, which can
  differ from `agent get`.
- A refusal keeps the server's code in `--json` `error.serverCode`:
  `BAD_USER_INPUT` (exit 2), `APP_NOT_FOUND` (exit 4; the same for an App you
  cannot read and one that does not exist), `WORKER_NOT_FOUND` (exit 4).
