# Titled composer border, 2026-12-13 (cli#3762)

Claude Code prints a session title inside the composer's top border. Both files
are `orca terminal read --screen --json` reads of idle workers on orca1, taken
read-only:

- `title-fills-line.json`: the title fills the line (one leading space, ending
  ` ─`).
- `title-at-right-end.json`: rule characters, then the title at the right end.

In both, the titled line is exactly as wide as the plain closing rule.

The lines from the last `✻` line down are byte for byte. Everything above it is
replaced by one `● (transcript removed)` line, the terminal handle is zeroed and
the other envelope fields are dropped.
