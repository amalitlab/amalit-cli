# A suspended account

When the server suspends an account, every call of its sessions, API keys and
workers is refused with `ACCOUNT_SUSPENDED`. The CLI now says so: every command
prints that the account is suspended on this server and that every call is
refused until the suspension is lifted, and exits **8**. It states only what the
CLI can check: nothing about the server's data, and nothing about who can lift
the suspension. With `--json` the error carries `"serverCode":
"ACCOUNT_SUSPENDED"`, which is how a script tells a suspension from any other
exit 8 (a plain `FORBIDDEN` carries no `serverCode`). It never suggests signing
in again, because that is refused too; `amalit auth logout` still works.

`amalit team host run` no longer retries a suspended account at full speed: it
reports `account-suspended` once, looks again at most once a minute, relaunches
no worker and sends no report of its own while suspended, and carries on at its
own pace by itself after the lift (`account-resumed`), with no restart. It
makes no promise about a worker that is already running: a worker's own command
that meets the suspension exits 8 itself, and that is the worker's exit, not
something the poller does or hides.

`UNAUTHENTICATED` (exit 3) and `FORBIDDEN` (exit 8) are unchanged. Ships before
amalit-server#9623; an older server never sends the code.
