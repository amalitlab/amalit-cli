# `GRANT_LIMIT_REACHED` now says how to free a slot

When the server refuses a new grant with `GRANT_LIMIT_REACHED` (hadron-server#8434, the cap on live pending grants),
the command now prints

> too many grants are waiting to be signed: withdraw a pending grant you requested (amalit team grant withdraw
> <grant-id>), or wait for one to be signed or to expire, then try again

instead of the server's bare text. It applies to `amalit team grant request`, `amalit team grant create`,
`amalit team grant add` with a folded name (`WORKERS_STAFF`, `APP_MEMBERS`) and `amalit secret client issue` (a read
client is a grant).

- **Unchanged:** the exit code is still **5** (cli#4479) and `--json` errors still carry
  `serverCode: "GRANT_LIMIT_REACHED"`.
- **No count, no owner.** The server's text is deliberately unspecific, so the CLI does not say how many grants are
  waiting or whether the requester's own queue or the App's is full, and it no longer repeats a number the server's
  text happens to carry.
- **A script that matched the server's sentence** on this refusal will not find it; match the exit code or
  `serverCode`.
