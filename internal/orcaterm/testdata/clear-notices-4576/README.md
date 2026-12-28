# A freshly cleared Claude Code terminal, captured (cli#4576)

`orca terminal read --screen --json` from a scratch terminal in this worktree, a few seconds after typing `/clear` at an
empty prompt: **Claude Code 2.1.358** (Haiku 5.5, auto mode), 2026-12-28. Verbatim except `id` set to `scratch` and the
terminal handle zeroed.

Both screens are the whole screen: the three-row logo block (version, model, directory), the **startup notices** Claude Code
draws under it, an empty box, and the auto-mode footer. Nothing else is on screen after a clear.

- `mail-notice.json`: the notices are `✉ You've got mail · a letter from the Claude Code team · /letter to open` and
  `1 more notice hidden (ctrl+o to expand)`. This is what Bo's and Petra's accounts drew on 2026-12-27 (cli#4576).
- `model-notice.json`: the same account after opening the letter (`/letter`, then `/clear`): the notice slot now holds
  `Dream even bigger with Opus 5.6 and Sonnet 5.6. /model to switch`, again with `1 more notice hidden`. So the slot rotates:
  a notice is not a fixed row, and a rule that names one notice would break again at the next rotation.

Why it matters: `IdleProof` takes the newest row above the box that is not chrome, and a notice row is none of the shapes it
knows, so it reads `unrecognized-chrome` and the helper's post-clear check never passes (`UnmatchedLine` names the row).
The logo block above it is what proves a fresh screen.

A recovery line typed straight after `/clear` is the first prompt of the cleared context (same session, same
capture method): the screen then shows the logo block and the notices, `❯ <the line>`, its answer and the turn's footer.

On a Claude Code upgrade, capture again the same way (`/clear` in a scratch terminal) and replace these files; a test that
fails on the new capture is the notice.
