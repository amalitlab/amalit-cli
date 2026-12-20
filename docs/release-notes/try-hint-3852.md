# A fresh Claude session's `Try "…"` hint is an empty composer

A Claude Code session that has had no prompt shows a dim example in its input
box, such as `Try "fix lint errors"`. It was read as typed text, so delivery
held every message to that session until its first prompt. It is now read as an
empty composer and as idle: `team host run`, `team push`, and
`orca terminal status` and `input` treat such a session as ready.

Text you type is still held, the hint's own words included. No command, flag or
`--json` shape changes. Claude Code's manual mode (`⏸ manual mode on`) is still
not recognized, with or without the hint.
