# Five list commands read the paged twins (cli#4478)

Design as built. The server (hadron-server #2213) serves a paged twin of five list fields and will retire the
unpaged ones. The CLI moves its five list commands to the twins and never reads the old fields again.

| Command | Old field | Paged twin | Order | Needs server |
| --- | --- | --- | --- | --- |
| `calendar list` | `calendars` | `calendarsPage` | id | 0.130.0 |
| `email folders` | `exchangeFolders` | `exchangeFoldersPage` | id | 0.130.0 |
| `mcp-server tools` | `mcpServerTools` | `mcpServerToolsPage` | name | 0.130.0 |
| `ai-config list` (resolved) | `resolveAiServiceConfigs` | `resolveAiServiceConfigsPage` | name, after the innermost-owner dedup | 0.128.0 |
| `conversation history` | `chatHistory` | `chatHistoryPage` | seq window | 0.129.0 |

## The rule (`internal/pagedread`)

- No paging flag: read to the end, 200 rows a request, and print what the command printed before (a bare `--json`
  array).
- `--limit` or `--offset`: ONE request, printed as `{items, total, hasMore}` with a footer
  `showing N of total T (<what total counts>); more follow: --offset X` (the `email connections` precedent).
  `--limit` takes 0..200 (0 counts only); a larger value is refused with exit 2 before any request.
- The offset advances by the rows received, and the read stops on `hasMore: false`: never on a short page or on `total`.
- An empty page that still says `hasMore` is a server fault: exit 7 (unavailable), after that one request.
- A repeated row (by the order key) is dropped, and a `total` that changed between requests is noticed; either prints
  one warning on stderr. An iteration cap bounds a server that never says it is done.
- An older server's validation refusal of the page field is turned into a refusal naming the minimum server version
  (exit 2). There is no fallback to the old field: it is being retired, and a fallback would read a list nobody bounds.
  The refusal reads only the framework's rejected-field error for that one field (`api.IsFrameworkValidationOnlyFor`).

## Per command

- **`conversation history`** keeps its window: the newest 20 with no flag, `--limit` 1..200 (0 stays refused),
  `--before-seq`, no `--offset`, and a `--json` object. It gains `total` (the whole conversation, whatever
  `--before-seq` is) and `hasMore`; `nextBeforeSeq` is set when `hasMore` is true instead of when the window came back
  full. `hasMore: false` means no older window can be reached, not that you have everything (a message with no `seq`
  can never be a cursor).
- **`mcp-server tools`**: the page is null for a missing server and for a non-member, so it stays not-found (exit 4) on
  any page. `total` counts only the tools a run could call.
- **`ai-config list`**: only `--owner-type`, `--owner-id` and `--all-owners` select the management list. `--limit` and
  `--offset` alone page the resolved list (before this change they also selected the management list). The 200 refusal
  applies to the resolved list; the management list passes its limit through as before. `--with-endpoints` reads the
  page too. The `urn` probe of cli#1882 is kept, per page request, and remembered after the first refusal.
- **`calendar list`, `email folders`** (and `mcp-server tools`) call the provider once per request, so two pages can
  come from different replies; their `total` is what the provider returned for that request. `--limit 200` reads up to
  200 rows in one provider call.

## Tests

`internal/cmd/paged_twins_4478_test.go` was written red first (each pin answers only the page operation) and the old
command tests moved to the page wire. `internal/pagedread` carries the unit tests of the rule. Each guard has a mutant
that the tests kill: offset by rows received, stop on `hasMore`, empty-page refusal, de-dupe, `total` warning, the 200
cap, the offset floor, the older-server refusal, the footer's empty page, the ai-config selector, the history cursor, and
the null MCP page.

The coverage matrix marks the five page fields as commands and the five old fields as legacy spellings
(server retirement #2213). The server-side retirement and the portal's reads are out of scope.
