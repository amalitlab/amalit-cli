# An idle Codex session reads idle after a turn that ran a command

Codex 0.174.0 folds a finished turn's commands into a `▸ Worked for …` row
above its answer. That layout was not recognized, so the session read as not
idle (`locked`, `unrecognized`) and delivery held its messages. It now reads
`idle`: `team host run`, `team push` and `orca terminal status` treat it as any
other idle session.

An answer long enough to push that row off the screen is still not recognized
and is held, as before. No command, flag or `--json` shape changes.
