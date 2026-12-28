# Contexts: one CLI, several servers

Status: design-as-built. Asked for by Holger (2026-12-22): one person works with
several Amalit servers (the default, https://api-us.amalit.ai; us.amalit.ai; a laptop's own). The
third server listed when this was written, srv.hadronmemory.com, has been retired (cli#4582).

## Problem
`config.toml` held one global `server`. Changing it moved every later command, a
second terminal or a launchd unit included, and a forgotten `--server` sent a
command (and its settings: app, memory, org) to the wrong server. A saved `app`
meant for one server was also sent to another.

## Design
- `[contexts.<name>]` tables hold `server`, `app`, `memory`, `spec_memory`, `org`,
  `scope`. Names: lowercase letters, digits, `-`, `_`. `skills.installPrompt` and
  the `context` key stay machine-wide.
- Selection, first match wins: `--context`, `AMALIT_CONTEXT`, saved `context` key,
  none. `--server` and `AMALIT_SERVER` still override the context's server.
- A saved setting belongs to a server. With a context active, a source applies a key only when its server host is the
  host the command will use: the context's values when its server (else, for a file an older CLI wrote, the top-level one) is that host, the top-level values when the top-level server is that host. So a context for a second server
  never receives the first server's App, memory or org (review finding, cli#4383), and `--server` / `AMALIT_SERVER`
  naming a different host drops the saved values of the host it replaced. With no context active nothing changes.
- "The same server" (`sameServer`, cli#4438) means the same scheme, host and port: the scheme and host are lowercased, a
  scheme-less value reads as `https`, and a default port (443 for https, 80 for http) is dropped. `http://x` and
  `https://x` are two servers (QAAT, Holger 2026-12-24), so a setup that switches between the two spellings keeps its
  saved App, memory or org only for the spelling they were saved under. A value that cannot be read matches nothing,
  not even an identical unreadable value (it fails closed).
- No server-less context holds settings (cli#4439, QAAS, Holger 2026-12-24). `refuseServerlessSettings` judges the result
  of every context write (`SetContext`, `SetContextValues`, the active-context `Set`/`Unset`): a context may not end with
  settings and no `server`; the one server-less context is an empty one. The refusal names the context and the step that
  works: `amalit context add <name> --server <url>` first, or `amalit context rm <name>`; removing a server that still has
  settings says to unset them first.
- Reading is unchanged for a file an older CLI wrote: a server-less context with settings still shares the top-level
  server. Writes may only shrink it (so it can be pared down key by key), never add to it or change it; giving it a
  server or removing it also works.
- While a context is active, `Set`/`Unset` for a context key write into the
  context (`app set-active`, `memory set-active`, `org use`, `scope use`, `spec use`,
  `config set`), so a setting made for one server cannot leak into another.
- An unknown selected name is refused (exit 2) by `Factory.Config`; it never falls
  back to the top-level server. `amalit context ...` uses `ConfigLenient`, so
  `context use --none` repairs a stale name.
- Tokens were already per server host (`auth.Host(server)`); no change. That key drops the scheme and is not
  normalized like `sameServer`, so a stored credential still follows an http/https switch that the saved settings no
  longer follow (`RequireSecureURL` still refuses to send it over plain http except to loopback or with
  `AMALIT_ALLOW_HTTP=1`); the credential key is cli#4451. `AMALIT_TOKEN`, when set, still wins over every
  stored token and is sent to whichever server the command uses, with or without a context.
- A setter run while the active context was removed by another process is refused; it does not recreate the context.
- `context show|list|add --json` print the server URL redacted (no credentials, no query).
- The writer used to rewrite the file from the known keys only. It now also
  round-trips `[contexts]`, pinned by `internal/config/context_test.go`.

## Behaviour change
With a context active, a setting made by `app set-active`, `memory set-active`, `org use`, `scope use`, `spec use`
or `config set` no longer lands at the top level of `config.toml`: it is written into the active context (and a clear
removes it from there). With no context active nothing changes. A person who selected a context and then ran
`app set-active` expecting a machine-wide default must use `amalit context use --none` first. The same text is in
`amalit context --help`, `amalit config --help` and the root help.

## Not done
- No per-context token override, no import of an existing `--server` habit.
- A launchd/systemd unit pins its server with `AMALIT_CONTEXT=<name>` in its
  environment.
