# Claude Code's permission dialogs on 2.1.358 (cli#4686)

Raised in this repository's worktree (default permission mode), **Claude Code 2.1.358**, Haiku 5.5, in a terminal made with
`orca terminal create` and read with **`orca terminal read --screen --json`** (the read production uses), 2026-12-30. Each
prompt was declined with Esc; nothing was run or written. Rows are verbatim from the prompt that raised the dialog down:
the banner above it (which named the worktree path) is dropped. The `tmux capture-pane` reads an earlier head used drew a
blank spacer row before the hint; `orca terminal read` draws none, so no blank-row shape is matched.

| file | how it was raised | reads |
|---|---|---|
| `permission-bash-2.1.358.json` | asked to run `touch /tmp/x4686-bash` with the Bash tool | `locked/menu/permission_prompt` |
| `permission-edit-2.1.358.json` | asked to create `x4686-edit.txt` with the Write tool (a file CREATE; the name says "edit" for the prompt family) | `locked/menu/permission_prompt` |

What differs from the 2.1.346 capture (`../manual-mode-3863/permission.json`): the create prompt's question is
`Do you want to create <file>?`, and its second option is
`Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session (shift+tab)`. The Bash
prompt's shape is the same as before (its options are the 2.1.358 ones).

**Not captured, so not built:** the edit of an existing file ("make this edit to"), other tools' prompts, and any
version after 2.1.358. Those read `menu_or_question`. On an upgrade, raise each prompt again the same way and replace
these files; a test that fails on the new capture is the sign the dialog changed.
