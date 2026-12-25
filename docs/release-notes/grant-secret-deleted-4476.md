# Grants: SECRET_DELETED (cli#4476)

A deleted App secret now ends its grants with a state of their own, `SECRET_DELETED` (amalit-server#8528). The CLI prints `state` as the server sends it, so the word already printed; this change names it where the state words and refusal codes are listed:

- Help for `team grant get`, `list`, `app-list` and `create` lists `SECRET_DELETED` among the state words; `team grant use` lists the refusal `GRANT_SECRET_DELETED` (exit 5, like the other use refusals); `signing-request get` says a request goes STALE when the grant's secret was deleted.
- `team grant app-list`, `create`, `revoke` and `withdraw` (the manager's read) carry `secretDeletedAt` beside `holderDepartedAt`: a `SECRET DELETED` column in `app-list`, a `secretDeletedAt: …` line in the others' text, and a `secretDeletedAt` key in `--json` (null while the secret stands, never absent). It needs a server that carries #8528; an older server answers an unknown-field error for these reads.
- `team grant rm` (folded name) treats `SECRET_DELETED` as an end state: it no longer sends a revoke for it and reports "the revoke did not take".
- `secret client revoke` accepts `SECRET_DELETED` as an already-ended answer (success, "already ended") instead of exit 7 "revoke not confirmed".
