# Contexts: small corrections after the context pins

- `amalit context show <name>` and `amalit context use <name>` for a context
  that does not exist now exit 2 (usage), as `context unset` and a selected
  `--context` already did. They exited 4 (not found) before the context pins
  (#4385). Scripts that tested for 4 on these two commands should test for 2.
  `context rm <name>` still exits 4.
- `amalit context unset <name> <key>` for a key the context never held now says
  `<key> was not set (nothing changed)` instead of `removed`. The exit code,
  the file and `--json` are unchanged.
- `context unset` accepts `spec-memory` as well as `spec_memory`.
