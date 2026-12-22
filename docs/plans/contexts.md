# Contexts: one CLI, several servers

Status: design-as-built. Asked for by Holger (2026-12-22): one person works with
several Amalit servers (us.amalit.ai, srv.hadronmemory.com, a laptop's own).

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
- While a context is active it owns app, memory, spec_memory, org and scope: a key it does not hold reads empty and never falls back to the top-level value (those name things on one server). Only `server` falls back, so a context cannot have no server.
- While a context is active, `Set`/`Unset` for a context key write into the
  context (`app set-active`, `memory set-active`, `org use`, `scope use`, `spec use`,
  `config set`), so a setting made for one server cannot leak into another.
- An unknown selected name is refused (exit 2) by `Factory.Config`; it never falls
  back to the top-level server. `amalit context ...` uses `ConfigLenient`, so
  `context use --none` repairs a stale name.
- Tokens were already per server host (`auth.Host(server)`); no change.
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
