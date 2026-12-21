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
the `hadronmemory.com` domain (renamed to `us.amalit.ai` afterwards, #4193),
the `x-hadron-memory-keys` header, the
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
  directories keep theirs with owner rwx added, so the copy can fill them.
  A symlinked root (`~/.config/hadron` from a dotfiles checkout) is followed.
- Left out and named on stderr: a symlink inside the tree, neither followed
  nor recreated, because the CLI creates no symlinks (the example runners'
  containment premise, cli#2813); and an entry the user may not read (a
  root-owned file from `sudo hadron`), which would otherwise stop every
  command. Left out silently: an entry gone by the time it is read (a
  running `hadron` removes its own lock and temporary files) and sockets,
  pipes and devices. Any other error fails the copy. Creating the amalit
  directory by hand skips the copy.
- Coexistence with a running `hadron` poller is safe for its files, but the
  two pollers' run locks live in different state directories: the how-to
  says to stop the `hadron` poller before starting `amalit team host run`,
  and how to refresh a state copy taken earlier.

The keychain cannot list a service's accounts, so it is migrated a token at a
time: `Keyring.Get` falls back to the `hadron-cli` service when `amalit-cli`
has nothing for the host, copies the token over (best effort) and returns it;
an error reading hadron's entry is returned, not read as "not signed in"
(#125).
`Keyring.Delete` removes both, or a logout would be undone by the next
`Get`. hadron's entry otherwise stays.

## Tests

`internal/config/migrate_4130_test.go` (copy, modes, links named not copied, once only, no
hadron, 50 concurrent first runs, a failed copy leaves nothing, a symlinked
root) and `internal/auth/store/keyring_legacy_4130_test.go` (read-through and
copy, delete removes both) against a fake keychain backend.

Gotcha found while building it: a test run created `~/.config/amalit/.lock`
(`internal/auth`, `internal/cmd/team`) and
`~/.local/state/amalit/hosts/*/host-run.lock` (`internal/cmd`) in the real
home; before the rename the same leak went into `~/.config/hadron` unnoticed.
An empty amalit directory makes the migration skip on that machine for good.
The three packages' `TestMain` now point
`XDG_CONFIG_HOME` and `XDG_STATE_HOME` at a temporary directory. A machine
that ran an older suite may still hold such a directory; the how-to says how
to check.
