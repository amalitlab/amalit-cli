# Claude Code's blocking dialogs, captured (cli#4604 slice A)

`orca terminal read --screen --json` from scratch terminals on team2, 2026-12-30, **Claude Code 2.1.358**, Haiku 5.5. No
worker was bound in the scratch folders and no dialog was answered. Verbatim except `_meta` dropped, `id` set to
`scratch` and the terminal handle zeroed. One other row is changed, as noted below.

| file | how it was raised | reads |
|---|---|---|
| `login-method.json` | `claude` with a config home that has never been used: the theme picker, Enter, then this dialog. A worker's terminal on team2 showed the same rows the same day (a field screen, not committed). | `locked/menu/login_required` |
| `trust-folder.json` | `claude` with the fleet's config home in a folder it had never seen. Declined by closing the terminal, never trusted. The three shell-echo rows above the dialog named the account's config path, so they were replaced by one redacted row (`orca@team2:~/scratch$ claude --model haiku`). | `locked/menu/trust_folder` |
| `theme-picker.json` | the first screen of the never-used config home: a dialog that is **not** on the list. | `locked/unrecognized` (fail closed) |

The permission dialog is the real capture from cli#3863, `../manual-mode-3863/permission.json` (2.1.346, a Bash
`touch`). It reads `locked/menu/permission_prompt`.

**Not captured, so not built:**
- `account_mismatch` ("This session belongs to another account"): team2 has one Claude account (`orca account list`).
  A capture needs a second login.
- The `/voice call` and `Allow rule … use an exact value` notices: none of team2's 119 live screens showed either.

Each dialog is matched against the whole bottom of the screen (`dialogs.go`): every row from the dialog's first row to the
last drawn row must be the captured one. On a Claude Code upgrade, raise each dialog again the same way and replace
these files. A test that fails on the new capture is the sign the dialog has changed.
