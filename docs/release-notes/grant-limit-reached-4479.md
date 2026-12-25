# `GRANT_LIMIT_REACHED` exits 5

`amalit team grant request` and `amalit team grant create` now exit **5** (conflict) when the server refuses the
request with `GRANT_LIMIT_REACHED` (hadron-server#8391): the requester already has 50 live pending grants in the App,
or the App has 500. Before this the refusal fell through to the default exit **1**.

- **Why 5.** It is neither the caller's input (2: no flag changes it) nor a permission (8). It is a state that a freed
  slot clears, the class the neighbouring `GRANT_NOT_PENDING`, `GRANT_EXPIRED` and `GRANT_TERMS_UNREPRESENTABLE` already
  use. Withdraw one of your pending grants, or wait for one to be signed or to expire, then ask again.
- **A script that tested for exit 1** on this refusal now sees 5. `--json` errors already carried
  `serverCode: "GRANT_LIMIT_REACHED"`; that is unchanged.
- `MAX_USES_TOO_LARGE`, a reason of `GRANT_TERMS_INVALID`, stays exit 2.
