# Reset end-to-end harness (cli#4579, phase 5 of cli#4575)

Design as built. The harness judges a context reset on a **disposable** worker from evidence, never from the screen.

## What is here

| Piece | Where | What it does |
|---|---|---|
| Judge | `internal/resete2e/judge.go` | The five assertions of a passing reset, each with its own reason code. |
| Case table | `internal/resete2e/cases.go` | Every row of the issue: 16 reset-path cases, 2 clause cases, the other-callers case; the four shapes; the tools. Each case carries its fault plan or helper switches and its own check. |
| Disposable guard | `internal/resete2e/target.go` | A run is refused before anything starts unless the worker's name starts `e2e-disposable-`, it is bound in the one named test App, and its worktree is strictly inside the scratch root (no `..`). |
| Fault runner | `internal/resete2e/shim.go`, `exec.go` | `reset-e2e orca-shim` is the `orca` the CLI under test finds first in PATH. By plan it drops a reply (the call runs, its answer is lost), delays a call, or refuses it (never reaches orca); everything else passes through. The call log holds verb and fault, never arguments. |
| Orchestration | `internal/resete2e/run.go` | Every case on every shape; cleanup after every run, a failed one too; one post per failure: `case`, `shape`, `tool`, reason codes. |
| Versions, hooks | `run.go` | `Versions.Changed` for the "report after a version change" rule; the hook table as facts (`HookFact.Differs` flags a documented answer that did not hold). |
| Command | `cmd/reset-e2e` | `run`, `orca-shim`, `cases`. Not in the release build (goreleaser builds `cmd/amalit` only). |

## The re-gate's conditions (Xan, 2026-12-28 08:00Z)

- **Throwaway config home** (`confighome.go`): every run gets `home-*` inside the scratch root with `CLAUDE_CONFIG_DIR` and `CODEX_HOME` pointing into it (`XDG_CONFIG_HOME` is not redirected: amalit finds the host login there, and an agent that cannot run amalit cannot reset; the two live runs showed it), removed at cleanup; the driver is given it. `RealConfigPaths` names the operator's own `CLAUDE.md`, `AGENTS.md` and settings files; a run that changes, creates or deletes one fails with `real-config-touched` (digests taken before and after).
- **Versions**: `claude`, `codex`, `orca` and `amalit` versions are read each run and kept in `--state-file`; a change from the last run is posted once, pass or fail.
- **Cost and cap**: 12 of the 19 cases have the agent take turns (`Case.ModelUse`), so one run of every case is 12 agent sessions for each shape (48 across the four shapes) for one tool. `--daily-cap` (default 60 model-using runs per UTC day, 0 for none) is kept in the state file; a run over it is reported as `daily-cap-reached`, never silently skipped. The cost of one session is not measured: no live run has been made.

## The seam to a live host

What touches a live agent is a **driver** the host supplies: `<driver> start|reset|cleanup`, called with the case, shape, tool, fault plan and helper switches in the environment. `reset` prints the `Evidence` as JSON; an unknown field is refused, so a driver cannot hand the judge anything it does not read. Bringing up a disposable worker needs a test App and a worker of its own, which carry no production grant and are the host's to create; the judging does not depend on how.

## The orca1 driver (first cut)

`reset-e2e driver start|reset|cleanup` (`internal/resete2e/driver.go`; `scripts/reset-e2e-driver` is the executable `--driver` names). It needs `RESET_E2E_TERMINAL` (the Orca handle of the disposable worker's idle shell), `RESET_E2E_APP_ID` (the test App's id, which `whoami` in the worktree must report) and `RESET_E2E_KEY_FILE` (the disposable agent's API key; the agent's `apiKeyHelper` reads it at run time, this process never does) in the environment of `reset-e2e run`, besides what the run sets. Host, shapes and tools: a host with Orca and Claude Code, shapes `host-orca` and `hand-started`, the claude agent. Any other shape or tool is refused before anything is typed.

- **supports:** exit 0, or 64 when the case, shape or tool is not one the driver fills (this cut: the `normal` case, `host-orca` and `hand-started`, claude). `Run` skips such a combination (counted as skipped, nothing started, nothing posted, nothing against the cap).
- **Before typing anything** (`start`, `reset`, `cleanup`): Orca must say the terminal is in the scratch worktree and `whoami` there must name the disposable worker bound in the test App by id; otherwise `not-disposable`.
- **start:** seeds the throwaway home (`.claude.json`: onboarding done, the worktree trusted; `settings.json`: `amalit` commands allowed, `apiKeyHelper` reading the key file) so a first launch meets no dialog; writes an `orca` wrapper into the throwaway home's `bin/` that calls `reset-e2e orca-shim` (the fault runner), types one launch line into the terminal (`cd` the scratch worktree, the throwaway config home, the key read by the shell, the wrapper first on `PATH`, the plan and switches), waits for `tui-idle`, and records the agent's pid (the launch line writes `$$` and `exec`s the agent), the worker session and the binding.
- **reset:** types one instruction asking the agent to run `reset-context`, polls `--status --json` until a reset with a new ID has an outcome, waits for `tui-idle`, and builds the Evidence from the status record, the reset log (`logFile` from `--status`), the agent's transcripts (the run's own throwaway home holds only this run's), the recover file, `whoami` and whether the recorded pid is still the agent. It reads no screen.
- **cleanup:** removes the recover file, kills the agent's recorded pid and checks it is gone (an interrupt does not end Claude Code). The worker, the App and the worktree are Hugo's to retire (`tasks:run-a-short-lived-agent`).
- Not filled by this cut: the Evidence fields of the fault, draft, clause and hook cases (`HelperCount`, `Overdue`, the draft and dialog fields, the hook table's observations). Those cases need their own driver steps; a normal reset is judged on the five assertions. The first live run (the QA seat on orca1) is the normal case on `host-orca`.

## Judged from

The agent's own transcript (parsed to event kinds and names, never text), the recover file, `--status`, the status record, the reset log (once cli#4577 exists) and the fault runner's call log.

## Not here yet

- A live run: the test App and the disposable worker exist (QAPX), the driver is written and unit-tested against a fake host, and the first live run (the normal case, `host-orca`) is the QA seat's on orca1. Not yet: the fault, draft, clause and hook cases' driver steps, the 2.2.0 reproduction (4 of 24 passed), a Mac or Linux laptop run.
- The nightly schedule and the onboarding / version-change triggers (a host's cron or timer calling `reset-e2e run`).
- The reset log and recover file the cases read arrive with cli#4576 and cli#4577; the case checks read them as `Evidence` fields and need the driver to fill them.
- The hook table's observed answers (a live run per tool).

## Fixes after the first seats (PR #4589 at 144f42d6)

The fault runner's "Nth call" counts in a file beside the call log (a lock file), so it spans the `orca` processes of one run. A `reset` is taken as this ask's only when its ID is new and it started after the ask was typed. `--daily-cap` counts every started run (the driver always launches the agent). A worktree that resolves outside the scratch root through a symlink is refused. Left for later, named in the PR: the fault cases' `FaultFired` evidence (they are unsupported by this driver), a pid-reuse check, the cap's per-skip chat lines.

## The amalit login under the agent (condition 2, open for Xan's ruling)

A bound worktree runs amalit commands on the worker session's credential, which is stored under the host's amalit config (`XDG_CONFIG_HOME`); the person's own login is stored there too, and `--as-me` selects it. Redirecting `XDG_CONFIG_HOME` to an empty directory (as the first cut did) left the agent with no credential at all, so no reset could run. It is not redirected now. What narrows the exposure instead: the agent's permissions allow only the reset and the recovery line's own `team session` steps (`AllowedCommands`, pinned by a test), a prefix rule does not cover `amalit --as-me team …` and `team session start` is not on the list, so anything else stops at a prompt nobody answers; the Claude and Codex homes are still throwaway; the API key is read by `apiKeyHelper` from its file. Residual risk: a model-driven agent is not bound by a prompt it cannot answer only if the permission mode is the default, which the seeded `settings.json` does not set. A worker-scoped amalit key under a redirected config home would close it; that needs a credential this harness was not given (asked of the provisioning owner).
