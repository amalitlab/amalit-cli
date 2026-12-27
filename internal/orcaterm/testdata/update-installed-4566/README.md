# A Claude Code screen that waits for a background agent (cli#4566)

`waiting-for-agent.json`: a **real Claude Code 2.1.358** screen (Haiku 5.5, auto mode), captured with `tmux capture-pane`
(200 x 28) from a scratch session in an empty folder. One turn started a background subagent (`sleep 150`, run in the
background) and ended with `ok`; the capture is taken while the agent runs. The row above the box is
`✻ Waiting for 1 background agent to finish`, and the five rows between it and the box's top rule are the blank rows
the terminal grid really has there. The envelope is the shape `orca terminal read --screen --json` returns (the handle
is zeroed, `source` is `screen`). Everything above the first kept row is replaced by `● (transcript removed)`, so the
folder path in the logo row is not kept; trailing spaces are trimmed.

**What is real and what the tests add.** The file holds the capture as drawn. It has no update banner: the
`✔ Update installed · /restart to apply` row cannot be made to appear on demand (Claude Code draws it once, after an
auto-update installs). `update_installed_4566_test.go` therefore writes the banner into a blank row two rows above the
box's rule (right-aligned as the 3769 captures draw it), and swaps the waiting row for a completion line in the cases that
need one. Those rows are the tests' edit of a real screen, not a capture; a real capture of the banner in that position
would replace them.

A snapshot: it pins how the reader reads what 2.1.358 drew. On a Claude Code upgrade, capture it again the same way
(start a background subagent, end the turn, read the screen) and replace the file.
