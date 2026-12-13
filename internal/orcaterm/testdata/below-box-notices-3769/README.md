# Notices under Claude Code's composer box, 2026-12-13 (cli#3769)

Two `orca terminal read --screen --json` reads of idle workers on orca1
(Claude Code on that host: 2.1.346), taken read-only:

- `model-switch.json`: the model-switch line above the mode footer.
- `update-and-clear-rows.json`: the update notice right-aligned on the mode
  footer's row, and the `/clear` hint on a second row.

The lines from the last `✻` line down are byte for byte. Everything above it is
replaced by one `● (transcript removed)` line, the terminal handle is zeroed and
the other envelope fields are dropped.
