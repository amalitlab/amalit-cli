# Move from `hadron` to `amalit`

The CLI was called `hadron` until v2.0.0, which renamed it to `amalit`. No
`hadron` command ships with it. The platform keeps its names: Hadron, the
`hrn:` URNs and the `hadron_*` MCP tools. Its domain moved from
`hadronmemory.com` to `us.amalit.ai` (API `api-us.amalit.ai`, #4193); a
sign-in saved for `srv.hadronmemory.com` does not carry over to the new
default, so run `amalit auth login` again or pass `--server`.

## 1. Install `amalit`

With Homebrew, follow "Moving from `hadron`" in the [README](../../README.md#moving-from-hadron):
remove the `hadron` cask and its tap, then install the `amalit` cask from
`amalitlab/amalit-cli`. Otherwise take an `amalit_<version>_<os>_<arch>`
release archive, or `go install github.com/amalitlab/amalit-cli/v2/cmd/amalit@latest`.

## 2. Rename your environment variables

Every variable is now `AMALIT_*`: `AMALIT_TOKEN`, `AMALIT_SERVER`,
`AMALIT_ALLOW_HTTP`, `AMALIT_SPEC_MEMORY`, `AMALIT_CHAT_*`,
`AMALIT_INTAKE_ADAPTER`, `AMALIT_TEAM_GIT_DIR`, `AMALIT_HOST_KEY` and the rest.

`amalit` does not read the old names. While one you set yourself has a value
as `HADRON_*` and its `AMALIT_*` name is unset, every command exits 2 before
it runs and names the variables (never their values). Rename the variable in
your shell profile, CI secrets mapping or service unit. With both set,
`AMALIT_*` is read. A token you keep in `HADRON_TOKEN` to use several accounts
becomes `AMALIT_TOKEN` (see [Several accounts](authentication.md#several-accounts));
to use the browser login instead, unset it.

## 3. Run any command: your settings come along

The first `amalit` command on a machine copies, before it runs:

| From | To |
| --- | --- |
| `~/.config/hadron` (or `$XDG_CONFIG_HOME/hadron`): settings, the file-stored sign-in, host credentials, the accounts file | `~/.config/amalit` |
| `~/.local/state/hadron` (or `$XDG_STATE_HOME/hadron`): host state | `~/.local/state/amalit` |

It prints one line on stderr for each copy. It copies and does not move:
`hadron`'s directories stay as they were, so a `hadron` host poller still
running keeps its files. Once `amalit`'s directory exists, nothing is copied
again, so a setting you change with `hadron` afterwards does not follow.

Left out, each named on stderr: a symlink inside those directories (re-create
it if you need it) and a file you may not read, such as one `sudo hadron`
left owned by root (copy it yourself if you need it). If the copy fails
otherwise, the command does not run; fix the cause it names and run the
command again. To skip the copy altogether, create the amalit directory
yourself (`mkdir -p ~/.config/amalit ~/.local/state/amalit`) before the first
`amalit` command.

A sign-in kept in the OS keychain (service `hadron-cli`) is copied to
`amalit-cli` the first time `amalit` needs that server's token. `amalit auth
logout` removes both.

### If `~/.config/amalit` already exists

The copy is skipped. If that directory holds only `.lock` files (left by an
earlier run of this repo's test suite, for example) and you want hadron's
settings, first look at what is in it:

```sh
find ~/.config/amalit ~/.local/state/amalit -type f
```

If that lists only `.lock` files, remove the directory and run `amalit` again.
If it lists anything else (an `auth.json`, a `config.toml`), it is in use: do
not remove it.

```sh
rm -r ~/.config/amalit
```

Do the same for `~/.local/state/amalit` if you want hadron's host state too.
The two copies are separate, so each directory is skipped on its own.

### If a copy fails part-way

The settings copy and the state copy are separate. When one fails, the other
may already be done, and `amalit` keeps that one: a directory is only put in
place whole, so nothing is left half-copied. Fix the cause the message names
and run `amalit` again. The second run skips each directory that is already
there and copies the one that is not.

## 4. Scripts and hosts

Replace `hadron <command>` with `amalit <command>` in scripts, cron entries,
service units and agent instructions. Until that is done, a shell alias
(`alias hadron=amalit`) keeps interactive use working; a script does not see
an alias.

**Personal-data access hook.** A hook installed before the rename runs
`hadron team session record-pii-access`. That command is gone and the hook
discards its output, so it records nothing, with no error. The poller adds the
new hook to the Claude Code workers it launches, but it leaves the old entry in
place, and it never touches a Codex home or a hook you installed by hand. For
each of those, run `amalit team session install-pii-hook` (Codex: `--tool codex`,
then trust the hook with `/hooks`), and delete the old `hadron team session
record-pii-access` entry from `.claude/settings.local.json` or the Codex
`hooks.json`. The command names the file when it finds an old entry.

**Schedules.** A timer or cron entry made by `team health install`, `team usage
install` or `team host sweep install` runs the absolute path of the `hadron`
binary it was made with, and fails once that binary is gone. Run the same
`install` again with `amalit`, then remove the old entry with the matching
`uninstall` from `hadron` before you remove it. The unit and entry names keep
`hadron-team-*`.

**Hooks in existing worktrees.** The two hooks the poller adds to a worktree's
`.claude/settings.local.json` (`team session sync-model --hook` and
`record-pii-access`) were written with the `hadron` command. The poller adds the
`amalit` ones beside them and leaves yours as they are; the old `Stop` entry then
fails with "command not found" at the end of each turn. Delete both old entries.

**Agents a `hadron` poller launched** hold `HADRON_LAUNCH_GRANT` and
`HADRON_AGENT_PID`, which `amalit` does not read, so their `amalit` commands run
without a launch grant. Start the `amalit` poller, then let it relaunch them.

**Other things named `hadron`.** Delete a shell completion file installed under
the old name (`completions/hadron`, `_hadron`) and install the new one
(`amalit completion bash --help`). A Claude Code plugin installed from the
`hadron-cli` marketplace stops updating, because the repository's plugin
directory is now `plugins/amalit-cli`: add the new marketplace and install it
again. Release checksums of v1.x are signed by the old release workflow, so the
cosign command in the README, which pins `amalit-cli`, does not verify them.

**Stop the `hadron` poller before you start `amalit team host run`.** Each
keeps its own copy of the host state, so their run locks do not see each
other and both would serve the host. `amalit team host doctor` still
recognises a poller started as `hadron` until then. Agents a `hadron` poller
launched are relaunched by an `amalit` one.

The state was copied at the first `amalit` command on the machine. If the
`hadron` poller ran after that, `amalit`'s copy is older than hadron's: with
the `hadron` poller stopped, remove `~/.local/state/amalit` and run any
`amalit` command to copy it again, then start the `amalit` poller.
