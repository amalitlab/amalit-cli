# A suspended account

When the server suspends an account, every call of its sessions, API keys and
workers is refused with `ACCOUNT_SUSPENDED`. The CLI now says so: every command
prints that the account is suspended on this server, that nothing was deleted
and that it works again once the suspension is lifted, and exits **8**. With
`--json` the error carries `"serverCode": "ACCOUNT_SUSPENDED"`. It never
suggests signing in again, because that is refused too; `amalit auth logout`
still works.

`amalit team host run` no longer retries a suspended account at full speed: it
reports `account-suspended` once, looks again at most once a minute, relaunches
no worker and reports none as crashed, and carries on at its own pace by itself
after the lift (`account-resumed`), with no restart.

`UNAUTHENTICATED` (exit 3) and `FORBIDDEN` (exit 8) are unchanged. Ships before
amalit-server#9623; an older server never sends the code.
