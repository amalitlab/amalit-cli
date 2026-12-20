# Codex's collapsed work header (cli#3881)

`orca terminal read --screen --json` from a scratch terminal in a throwaway
worktree with no worker bound: Codex CLI 0.174.0 on orca1. Verbatim except
`_meta` dropped, `id` set to `scratch` and the terminal handle zeroed.

| file | state |
|---|---|
| `command-one-word` | idle, after a turn that ran `ls` |
| `command-one-word-tip` | the same, with a `└ Tip:` row under the answer |
| `command-paragraphs-tip` | idle, a three-paragraph answer |
| `no-command` | idle, after a turn that ran nothing: `Worked for` is BELOW the answer |
| `streaming-paragraphs`, `streaming-list` | the answer is still streaming: **no `Working` row**, no header for this turn, `esc to interrupt` in the footer |
| `submitted-no-working-row` | a new prompt just submitted under a completed turn: its echo is drawn, no `Working` row yet |
| `submitted-first-prompt` | the same, for a session's first prompt |
| `long-answer-header-off-screen` | idle, but the header has scrolled off, so it holds |

A turn that ran a command draws `▸ Worked for 3s • 7:44 PM` ABOVE its answer
once it completes, folding the preamble and the tool rows into it. In
openai/codex `rust-v0.174.0` the row's source, `FinalMessageSeparator`, is
added for a turn whose status is `Completed` (`chatwidget/protocol.rs`,
`transcript_view/turn_details.rs`).
