# Claude Code's `Try "…"` hint (cli#3852)

`orca terminal read --screen --json` from scratch terminals in a throwaway
worktree with no worker bound: Claude Code 2.1.346 and Codex CLI 0.174.0.
Verbatim except `_meta` dropped, `id` set to `scratch` and the terminal handle
zeroed.

| file | state | Orca `draft` |
|---|---|---|
| `hint-bypass` | fresh, `--dangerously-skip-permissions` | none |
| `hint-accept` | fresh, `--permission-mode acceptEdits` | none |
| `hint-accept-warning` | fresh, `acceptEdits`, a login-expiry warning above the box | none |
| `typed-hint-words` | the words of the hint typed by hand, not sent | the text |
| `hint-after-erase` | one letter typed, then erased | none |
| `typed-multiline` | two typed lines, not sent | the text |
| `codex-fresh` | fresh Codex | none |

What separates the hint from typed text: the hint is dim, so Orca leaves it in
the tail and reports no draft. Typed text is blanked from the tail and reported
as the draft.

The hint needs `promptSuggestionEnabled` to be on. A config that sets it to
`false` (the team's worker configs do) never draws it; start a scratch session
with `--settings '{"promptSuggestionEnabled": true}'` to see it.
