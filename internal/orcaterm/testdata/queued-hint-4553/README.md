# Claude Code's queued-message hint, captured (cli#4553, item 1 of the follow-ups to cli#4549)

`orca terminal read --screen --json` from a scratch terminal in this worktree: **Claude Code 2.1.358** (Haiku 5.5, auto
mode, `promptSuggestionEnabled` on). A long turn was running (the numbers 1 to 4000, one a line), and a second message
was typed and sent while it ran. Verbatim except `_meta` dropped, `id` set to `scratch` and the terminal handle zeroed.

What the capture shows: the box is empty (`❯`), the queued message is on the line above it with `⎿  Queued · ctrl+enter to
send now`, and Orca reports the hint as the screen's **draft**: `Press up to edit queued messages`. So in 2.1.358 the hint
reaches the composer reader through `Screen.Draft`, not through the box text the older hand-built screens used.

What it can and cannot do: it pins that the reader reads a real 2.1.358 screen as a held draft. It cannot notice a Claude
Code that later stops drawing the hint (a fixture is a snapshot). On a Claude Code upgrade, capture the screen again the
same way (start a long turn, queue a message, read the screen) and replace this file; a test that fails on the new
capture is the notice.
