# Claude Code's manual mode is recognized

A Claude Code session in manual mode draws `⏸ manual mode on` under its input
box. It was not recognized, so an empty box read as an unknown screen and
delivery held every message to that session. An empty box is now read as empty:
`team host run`, `team push`, and `orca terminal status` and `input` treat such a
session as they do one in the other modes.

Typed text, a running turn and a permission prompt are still held. Plan mode
(`⏸ plan mode on`) is still not recognized. No command, flag or `--json` shape
changes.
