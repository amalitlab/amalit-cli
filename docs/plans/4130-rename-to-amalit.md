# The CLI is `amalit` (hadron-cli#4130) — design as built

Holger decided on 2026-12-19 to rename the CLI from `hadron` to `amalit` as a
hard cut, in one PR with the remaining org-rename items. Release v2.0.0.

## What changed

| Was | Is |
| --- | --- |
| repo `amalitlab/hadron-cli` | `amalitlab/amalit-cli` |
| module `github.com/amalitlab/hadron-cli` | `github.com/amalitlab/amalit-cli/v2`, entrypoint `cmd/amalit` |
| binary, root command, error prefix `hadron` | `amalit` (no `hadron` alias ships) |
| cask `hadron`, tap `amalitlab/homebrew-hadron-cli`, archives `hadron_<v>_…` | cask `amalit`, tap `amalitlab/homebrew-amalit-cli`, archives `amalit_<v>_…` |
| `HADRON_*` variables the CLI reads or sets | `AMALIT_*` |
| `~/.config/hadron`, `$XDG_CONFIG_HOME/hadron` | `~/.config/amalit`, `$XDG_CONFIG_HOME/amalit` |
| `~/.local/state/hadron`, `$XDG_STATE_HOME/hadron` | `~/.local/state/amalit`, `$XDG_STATE_HOME/amalit` |
| keychain service `hadron-cli` | `amalit-cli` |
| bundled Claude plugin `hadron-cli`, skill `use-hadron-cli` | `amalit-cli`, `use-amalit-cli` |

Kept, because the server owns them: the product name Hadron, `hrn:` URNs,
the `hadronmemory.com` domain, the `x-hadron-memory-keys` header, the
`hadron_*` MCP tool names, `hadron-server` and the server's `HADRON_*` enum
values and codes.

Kept, because they name things on existing hosts and in repos that no
migration moves: example host paths (`/etc/hadron/host.yaml`), the
`.hadron-team` cache directory, a repo's `.hadron/config.json` and the
`refs/hadron/rescue/…` refs. Historical plans and release notes stay as
written.

## Environment variables: refused, not read

While a variable a person sets (`TOKEN`, `SERVER`, `ALLOW_HTTP`, …) has a
value as `HADRON_*` and its `AMALIT_*` twin is unset, every command exits 2
before it runs, naming the variables and never their values. A silent
fallback would keep the old names alive; ignoring them would send a request
to the default server without the user's token. Launch variables a poller
sets are not refused: an agent a `hadron` poller launched is relaunched by an
`amalit` one.

## First-run migration of config, sign-in and state

`config.MigrateFromLegacy`, called from `cmd.Execute` before any command:

- For the config directory and the state directory in turn: when amalit's
  does not exist (as anything) and hadron's does, copy hadron's whole tree
  into a temporary sibling (`.amalit-migrate-*`) and rename it into place.
  Print one line per copy on stderr.
- **Copy, never move.** A `hadron` poller still running on a host keeps its
  files; going back to `hadron` loses nothing.
- **Atomic.** Concurrent first runs (agents shell out in parallel) each make
  their own temporary copy; one rename wins, the losers discard theirs. No
  process sees half a copy.
- **A failed copy runs nothing** (exit 1): the command could otherwise create
  amalit's directory empty, and the old settings would be skipped for good.
- Regular files keep their permission bits exactly (the umask is undone);
  sockets, pipes and devices are skipped. A symlink inside the tree is
  neither followed nor recreated, because the CLI creates no symlinks (the
  example runners' containment premise, cli#2813): stderr names each one so
  the user can re-create it. A symlinked root (`~/.config/hadron` from a dotfiles checkout)
  is followed, and amalit's copy is a real directory.

The keychain cannot list a service's accounts, so it is migrated a token at a
time: `Keyring.Get` falls back to the `hadron-cli` service when `amalit-cli`
has nothing for the host, copies the token over (best effort) and returns it.
`Keyring.Delete` removes both, or a logout would be undone by the next
`Get`. hadron's entry otherwise stays.

## Tests

`internal/config/migrate_4130_test.go` (copy, modes, links named not copied, once only, no
hadron, 50 concurrent first runs, a failed copy leaves nothing, a symlinked
root) and `internal/auth/store/keyring_legacy_4130_test.go` (read-through and
copy, delete removes both) against a fake keychain backend.

Gotcha found while building it: a test run created `~/.config/amalit/.lock`
(`internal/auth`) and `~/.local/state/amalit/hosts/*/host-run.lock`
(`internal/cmd`) in the real home; before the rename the same leak went into
`~/.config/hadron` unnoticed. An empty amalit directory makes the migration
skip on that machine for good. Both packages' `TestMain` now point
`XDG_CONFIG_HOME` and `XDG_STATE_HOME` at a temporary directory. A machine
that ran an older suite may still hold such a directory; the how-to says how
to check.
