# Claude Code's permission dialogs on 2.1.358 (cli#4686)

Raised in a scratch folder (default permission mode, a throwaway git directory), **Claude Code 2.1.358**, read with
`tmux capture-pane -p` (not `orca terminal read`), 2026-12-30. Each prompt was declined with Esc; nothing was run or
written. Rows are verbatim except: the folder row in the banner (`~/scratch/p4686`) and the names `/tmp/x` and
`note.txt` replace the scratch paths.

| file | how it was raised | reads |
|---|---|---|
| `permission-bash-2.1.358.json` | asked to run `touch /tmp/x` with the Bash tool | `locked/menu/permission_prompt` |
| `permission-edit-2.1.358.json` | asked to create `note.txt` with the Write tool | `locked/menu/permission_prompt` |

What differs from the 2.1.346 capture (`../manual-mode-3863/permission.json`):
- **One blank row between the last option and the hint** (2.1.346 drew none). With it the old matcher did not name even
  the Bash prompt. The matcher takes exactly one blank row there, or none.
- The create prompt's question is `Do you want to create <file>?`, and its second option is
  `Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session (shift+tab)`.

**Not captured, so not built:** the edit of an existing file ("make this edit to"), other tools' prompts, and any
version after 2.1.358. Those read `menu_or_question`. On an upgrade, raise each prompt again the same way and replace
these files; a test that fails on the new capture is the sign the dialog changed.
