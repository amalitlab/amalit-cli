# Page-sibling lists (cli#4632, tightened in cli#4651)

amalit-server#9357 (cor:api:120:04) gave sixteen top-level lists a page sibling: `<field>Page(limit, offset)` answers
`{ items, total, hasMore }`, default 20, at most 200, `limit 0` = the count only, and never a size refusal.

## Contract

- `internal/api/lists` keeps each old `gen.X` signature and answer type, so a command moves to the page by changing the
  package it calls. `--json` shapes do not change, and every row is returned.
- `api.ListPaged` reads pages of 200 to `hasMore` false. `api.ListPagedUpTo(max)` stops at `max` and trims to exactly
  `max`, **also when the server sends more than it was asked for**; the page path and the fallback both honour a
  user's `--limit`.
- The loop is bounded (1000 pages, 200 000 rows) and fails with a message instead of showing a cut list. A page that says
  `hasMore` but sends no rows fails at once, naming the field and the offset.
- Older server: only the parsed unknown-field rejection for the page field (`api.IsUnknownTypeField`, never its message
  text) reads the old operation, and only on the **first** page. Any other failure, or the same rejection on a later
  page, is returned as it is.
- A page field answered with null is a malformed answer, not an empty list, except `agentTaskTreePage`, which is
  nullable and means an empty tree.
- **Offset paging is not a snapshot.** A row added or removed between two pages can shift the rest, so a long list read
  while it changes may repeat or skip a row. Each page is consistent; the whole is not as of one moment.

## Pins

`internal/api/listpaged_4632_test.go` (loop, cap, trim, first-page-only fallback, exact-rejection fallback) and
`internal/api/lists/wrappers_4651_test.go` (one table over all sixteen wrappers: 450 rows over three pages, a nil page,
and the older-server fallback). Each was run against a mutant that breaks the rule it pins.
