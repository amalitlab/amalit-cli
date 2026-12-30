# Claude Code's blocking dialogs, captured (cli#4604 slice A)

`orca terminal read --screen --json` from scratch terminals on team2, 2026-12-30, **Claude Code 2.1.358**, Haiku 5.5. No
worker was bound in the scratch folders and no dialog was answered. Verbatim except `_meta` dropped, `id` set to
`scratch` and the terminal handle zeroed. The rows that named a host path are changed, as noted below: the repo is public, and
the path named the host's session folder, a worker id and a session id.

| file | how it was raised | reads |
|---|---|---|
| `login-method.json` | `claude` with a config home that has never been used: the theme picker, Enter, then this dialog. A worker's terminal on team2 showed the same rows the same day (a field screen, not committed). The shell-echo row above it is replaced by the redacted row below. | `locked/menu/login_required` |
| `trust-folder.json` | `claude` with the fleet's config home in a folder it had never seen, whose path is too long for one row: Claude Code draws it as two `│` rows. Declined by closing the terminal, never trusted. The three shell-echo rows above the dialog named the account's config path, so they were replaced by one redacted row (`orca@team2:~/scratch$ claude --model haiku`); the first `│` row's path is replaced by a made-up one (`/home/orca/scratch/a-folder-name-…`), the second (`│ /trustprobe2`) is as captured. | `locked/menu/trust_folder` |
| `trust-folder-short.json` | the same, in a folder whose path fits the width: Claude Code draws it as one plain row, with no `│`. The shell-echo rows are replaced by the redacted row, and the folder row's path by `/home/orca/scratch/tp4604`. | `locked/menu/trust_folder` |
| `theme-picker.json` | the first screen of the never-used config home: a dialog that is **not** on the list. The shell-echo row above it is replaced by the redacted row. | `locked/unrecognized` (fail closed) |

The permission dialog is the real capture from cli#3863, `../manual-mode-3863/permission.json` (2.1.346, a Bash
`touch`). It reads `locked/menu/permission_prompt`. cli#4686 adds two captures from Claude Code **2.1.358**
(Haiku 5.5, `--permission-mode default`, a tmux pane of 120x40 on team2, 2026-12-30; neither prompt was answered,
both were declined with Esc and nothing was created): `../manual-mode-3863/permission-bash-2.1.358.json` (a Bash `touch`, the
question "Do you want to proceed?") and `../manual-mode-3863/permission-edit-2.1.358.json` (a Write of a new file, the
question "Do you want to create <file>?"). Both read `locked/menu/permission_prompt`. Each keeps the screen from the
prompt that raised it down; the banner above (which named a worker's worktree path) is dropped, and, as `orca terminal
read` does, the blank spacer rows tmux shows are not in the tail. Only these two shapes are matched: an edit of an
existing file, a delete or another tool's prompt was not captured and reads `menu_or_question`.

**Not captured, so not built:**
- `account_mismatch` ("This session belongs to another account"): team2 has one Claude account (`orca account list`).
  A capture needs a second login.
- The `/voice call` and `Allow rule … use an exact value` notices: none of team2's 119 live screens showed either.

Each dialog is matched against the whole bottom of the screen (`dialogs.go`): every row from the dialog's first row to the
last drawn row must be the captured one. On a Claude Code upgrade, raise each dialog again the same way and replace
these files. A test that fails on the new capture is the sign the dialog has changed.
