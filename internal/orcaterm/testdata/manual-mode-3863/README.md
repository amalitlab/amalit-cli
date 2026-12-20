# Claude Code's manual-mode footer (cli#3863)

`orca terminal read --screen --json` from scratch terminals in a throwaway
worktree with no worker bound: Claude Code 2.1.346, `--permission-mode default`.
Verbatim except `_meta` dropped, `id` set to `scratch` and the terminal handle
zeroed. `promptSuggestionEnabled` was off except for `manual-hint`.

| file | state | line under the box |
|---|---|---|
| `manual-fresh` | fresh | `⏸ manual mode on · ← 1 agent` |
| `manual-hint` | fresh, the dim `Try "…"` hint | the same |
| `manual-done` | after a finished turn | the same |
| `manual-after-erase` | text typed, then cleared with Ctrl-U | the same |
| `manual-shell` | after a turn, a background shell running | `⏸ manual mode on · 1 shell · ← 1 agent · ↓ to manage` |
| `manual-typed` | typed, not sent (Orca `draft` holds the text) | `⏸ manual mode on` |
| `manual-thinking` | a turn running | `⏸ manual mode on · esc to interrupt · ← 1 agent` |
| `manual-working` | a turn's first moment, its hook running | the same |
| `manual-cycled` | cycled with Shift-Tab through the other modes and back | the same |
| `plan-mode` | plan mode, after a turn | `⏸ plan mode on (shift+tab to cycle) · ← 1 agent` |
| `permission` | a permission prompt, which replaces the box | none |

No `(shift+tab to cycle)` is drawn in manual mode (`manual-fresh`,
`manual-cycled`), so the closed shape does not take it. Plan mode is not
recognized (out of scope for cli#3863).

`manual-after-erase` and `manual-cycled` have a notice above the box, so they
read empty but not idle, as they do under any other footer.
